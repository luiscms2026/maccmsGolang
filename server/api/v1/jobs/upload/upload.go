// Package upload is the HTTP adapter for the D16 通用上传 slice
// (16-jobs.md A 核心功能; reference/raw/routes.tsv 458-461). It maps the
// already-implemented upload service (server/service/jobs/upload, S1605) to
// the /admin/uploads route family:
//
//	POST /admin/uploads               Store       (upload.create)
//	GET  /admin/uploads/limits        Limits      (upload.create|config.read|
//	                                               config_scope.upload|vod.*|art.*|manga.*|website.*)
//	POST /admin/uploads/presign       Presign     (upload.create)
//	POST /admin/uploads/fetch-remote  FetchRemote (upload.create)
//
// The business rules (extension whitelist, real-MIME sniff, image recode,
// annex ledger write, presign gate, SSRF guard) all live in the upload service
// package; this adapter only performs the v11 controller-level duties:
// resolve the actor, enforce the coarse permission point before any service
// call, validate the request shape (allowed keys + field rules), then map the
// service's sentinel errors to HTTP.
//
// 权限与副作用：权限点检查在一切 service 调用之前，拒绝的请求绝不触达存储、
// 绝不登记 annex 台账、绝不签发预签名 URL。默认拒绝：nil ActorResolver 拒绝
// 一切请求。
//
// 错误映射（与 v11 ErrorCode 一一对应）：
//
//	upload_presign_disabled → 403（预签名开关默认关闭）
//	upload_type_invalid / upload_ext_forbidden / upload_mime_mismatch /
//	upload_image_recode_failed / upload_too_large / upload_remote_blocked /
//	upload_remote_fetch_failed → 422
//	validation_failed → 422（请求形状非法）
//
// 已知差异（跟随 service 切片，不在本包内补做）：
//   - `thumb`：接受并校验为布尔，但缩略图生成不在 S1605 UploadService 能力内，
//     thumb=true 成功时不产出 `thumbs` 键（v11 会多一个 thumbs 键）。
//   - 上传/抓取响应的 `url`（公开地址）与 `remote_url`（v10 上传驱动）不在
//     Go service 切片内，响应只回 `file`（=path），URL 解析由整合人经
//     annex.Service.ResolveURL 补齐。
//   - `imgdata`（base64 图片）在适配层解码后复用 Store；「声明扩展名非法」与
//     「base64 解码失败」同时发生时错误优先级与 v11 略有差异（先报
//     validation_failed），双非法输入属病态场景。
//
// This package does not register routes into the global router (shared wiring
// stays with the integrator); InitUploadRouter exposes the route group for
// mounting and tests. The upload.create permission-point declaration and the
// production ActorResolver live in the integrator's router package, exactly as
// the sibling jobs/backup adapter documents.
package upload

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	jobsupload "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/upload"
	"github.com/gin-gonic/gin"
)

// Canonical Casbin actions for the coarse permission-point checks, mirroring
// v11 routes.tsv 458-461. A role holding the upload.create point carries these
// three (path, method) policies; the super-admin Wildcard authorizes all of
// them via Set.Allows.
var (
	uploadActionStore       = permissions.Action{Path: "/admin/uploads", Method: http.MethodPost}
	uploadActionPresign     = permissions.Action{Path: "/admin/uploads/presign", Method: http.MethodPost}
	uploadActionFetchRemote = permissions.Action{Path: "/admin/uploads/fetch-remote", Method: http.MethodPost}
)

// limitsReadActions are the concrete actions granted by the 14 v11 permission
// points on GET /admin/uploads/limits (upload.create | config.read |
// config_scope.upload | vod.read/create/update | art.read/create/update |
// manga.read/create/update | website.read/create/update). Any one authorizes
// the read-only limits endpoint — the upload control is embedded in the
// content-editing pages, so any content-edit or config-read role may read the
// limits. The point-name → action expansion is the integrator's catalog
// responsibility; this adapter pins the concrete (path, method) pairs for the
// coarse check, exactly like the sibling jobs/backup and collects adapters.
var limitsReadActions = []permissions.Action{
	uploadActionStore, // upload.create
	{Path: "/admin/config/:scope", Method: http.MethodGet}, // config.read
	{Path: "/admin/config/upload", Method: http.MethodGet}, // config_scope.upload
	{Path: "/admin/vods", Method: http.MethodGet},          // vod.read
	{Path: "/admin/vods", Method: http.MethodPost},         // vod.create
	{Path: "/admin/vods/:id", Method: http.MethodPut},      // vod.update
	{Path: "/admin/arts", Method: http.MethodGet},          // art.read
	{Path: "/admin/arts", Method: http.MethodPost},         // art.create
	{Path: "/admin/arts/:id", Method: http.MethodPut},      // art.update
	{Path: "/admin/mangas", Method: http.MethodGet},        // manga.read
	{Path: "/admin/mangas", Method: http.MethodPost},       // manga.create
	{Path: "/admin/mangas/:id", Method: http.MethodPut},    // manga.update
	{Path: "/admin/websites", Method: http.MethodGet},      // website.read
	{Path: "/admin/websites", Method: http.MethodPost},     // website.create
	{Path: "/admin/websites/:id", Method: http.MethodPut},  // website.update
}

// maxMultipartMemory is the gin multipart memory threshold (bytes above spill
// to the SAPI-equivalent temp buffer; the file size itself is enforced by the
// service as upload_too_large).
const maxMultipartMemory = 32 << 20

// uploadTimeLayout is the v11 annex.created_at datetime string (PHP
// date('Y-m-d H:i:s')).
const uploadTimeLayout = "2006-01-02 15:04:05"

// imgdataPrefixRe mirrors v11 UploadService::IMGDATA_PREFIX
// (/^(data:\s*image\/(\w+);base64,)/): a case-insensitive data-URI prefix whose
// capture is the declared image extension.
var imgdataPrefixRe = regexp.MustCompile(`(?i)^data:\s*image/([0-9a-z_]+);base64,`)

// allowedMids is the v11 AdminUploadValidate mid whitelist (AnnexMid: vod/art/
// topic/actor/role/website/manga).
var allowedMids = map[int32]bool{
	annex.MidVod:     true,
	annex.MidArt:     true,
	annex.MidTopic:   true,
	annex.MidActor:   true,
	annex.MidRole:    true,
	annex.MidWebsite: true,
	annex.MidManga:   true,
}

// ActorResolver resolves the current admin's identity (id) and permission set
// from the request. Production wiring supplies a JWT-claims + Casbin-backed
// implementation; tests supply a synthetic one. A nil set denies everything
// (default deny).
type ActorResolver interface {
	Resolve(c *gin.Context) (id uint, set *permissions.Set, err error)
}

// Uploader is the minimal slice of jobsupload.UploadService this adapter needs.
// A concrete *jobsupload.UploadService satisfies it.
type Uploader interface {
	Store(ctx context.Context, in jobsupload.StoreInput, data []byte) (*annex.Record, error)
}

// Presigner is the minimal slice of jobsupload.PresignService this adapter
// needs. A concrete *jobsupload.PresignService satisfies it.
type Presigner interface {
	Presign(ctx context.Context, in jobsupload.PresignInput) (*jobsupload.PresignResult, error)
}

// RemoteFetcher is the minimal slice of jobsupload.RemoteUploadService this
// adapter needs. A concrete *jobsupload.RemoteUploadService satisfies it.
type RemoteFetcher interface {
	Fetch(ctx context.Context, url string, mid int32, rid int64) (*annex.Record, error)
}

// configProvider reads the upload-scope config on each limits call, mirroring
// v11's per-call ConfigService::get('upload') read.
type configProvider func() jobsupload.Config

// UploadApi is the HTTP adapter for the /admin/uploads route family.
type UploadApi struct {
	uploader  Uploader
	presigner Presigner
	fetcher   RemoteFetcher
	actor     ActorResolver

	config       configProvider
	retainDays   int
	publicPrefix string
}

// Option configures an UploadApi.
type Option func(*UploadApi)

// WithConfig injects the upload-config provider used by Limits (default:
// jobsupload.DefaultConfig).
func WithConfig(fn configProvider) Option {
	return func(a *UploadApi) { a.config = fn }
}

// WithRetainDays injects the upload.retain_days value reported by Limits
// (v11 default 30).
func WithRetainDays(d int) Option {
	return func(a *UploadApi) { a.retainDays = d }
}

// WithPublicURLPrefix injects the disk public URL prefix reported by Limits
// (v11 filesystem.disks.<disk>.url, fallback "/storage").
func WithPublicURLPrefix(p string) Option {
	return func(a *UploadApi) { a.publicPrefix = p }
}

// NewUploadApi builds the adapter. uploader/presigner/fetcher/actor are
// required; a nil actor denies every request (default deny), and a nil service
// is a programming error surfaced as 500 on first use.
func NewUploadApi(uploader Uploader, presigner Presigner, fetcher RemoteFetcher, actor ActorResolver, opts ...Option) *UploadApi {
	a := &UploadApi{
		uploader:     uploader,
		presigner:    presigner,
		fetcher:      fetcher,
		actor:        actor,
		config:       jobsupload.DefaultConfig,
		retainDays:   30,
		publicPrefix: "/storage",
	}
	for _, opt := range opts {
		opt(a)
	}
	return a
}

// InitUploadRouter mounts the /admin/uploads route family (reference/raw/
// routes.tsv 458-461) onto the given router group. The caller owns the group
// prefix (/admin) and the JWT + permission middleware upstream.
func InitUploadRouter(group *gin.RouterGroup, api *UploadApi) {
	group.POST("uploads", api.Store)
	group.GET("uploads/limits", api.Limits)
	group.POST("uploads/presign", api.Presign)
	group.POST("uploads/fetch-remote", api.FetchRemote)
}

// Store handles POST /admin/uploads: the server-side upload landing path
// (multipart `file`, or base64 `imgdata` for images). Coarse point:
// upload.create. The file bytes are read once, then handed to UploadService
// (extension whitelist + size cap + real-MIME sniff + recode + annex ledger
// write); a validation failure writes nothing.
func (a *UploadApi) Store(c *gin.Context) {
	if !a.authorized(c, uploadActionStore) {
		return
	}
	if a.uploader == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	in, data, ok := a.bindStore(c)
	if !ok {
		return
	}
	rec, err := a.uploader.Store(c.Request.Context(), in, data)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toAnnexView(rec), c)
}

// Limits handles GET /admin/uploads/limits: the read-only upload limits for the
// content-editing upload control (extension whitelists + size caps + presign
// switch + image quality + retain days + public URL prefix, v11
// ConfigService::uploadLimits). Authorized by any of the 14 v11 points that
// embed the upload control (limitsReadActions).
func (a *UploadApi) Limits(c *gin.Context) {
	if !a.authorizedAny(c, limitsReadActions) {
		return
	}
	response.OkWithData(a.limitsView(), c)
}

// Presign handles POST /admin/uploads/presign: issue a presigned direct-upload
// URL. Coarse point: upload.create. The endpoint is gated behind
// config.upload.presign_enabled (default off) — a disabled feature is 403
// upload_presign_disabled, and no signer is ever reached.
func (a *UploadApi) Presign(c *gin.Context) {
	if !a.authorized(c, uploadActionPresign) {
		return
	}
	if a.presigner == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	in, ok := a.bindPresign(c)
	if !ok {
		return
	}
	res, err := a.presigner.Presign(c.Request.Context(), in)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(presignView{
		URL:       res.URL,
		Method:    res.Method,
		Key:       res.Key,
		Headers:   res.Headers,
		ExpiresIn: res.ExpiresIn,
	}, c)
}

// FetchRemote handles POST /admin/uploads/fetch-remote: download a pasted
// remote image through the SSRF guard and land it via the same recode + annex
// path as a server-side upload. Coarse point: upload.create. A private/
// loopback/reserved target is rejected 422 upload_remote_blocked with no
// object/ledger write.
func (a *UploadApi) FetchRemote(c *gin.Context) {
	if !a.authorized(c, uploadActionFetchRemote) {
		return
	}
	if a.fetcher == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	rawURL, mid, rid, ok := a.bindFetchRemote(c)
	if !ok {
		return
	}
	rec, err := a.fetcher.Fetch(c.Request.Context(), rawURL, mid, rid)
	if err != nil {
		a.writeServiceError(c, err)
		return
	}
	response.OkWithData(toAnnexView(rec), c)
}

// resolveActor resolves the actor's permission set, writing the failure
// response (401/403) and returning ok=false on denial. It runs before any
// service call.
func (a *UploadApi) resolveActor(c *gin.Context) (*permissions.Set, bool) {
	if a.actor == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	_, set, err := a.actor.Resolve(c)
	if err != nil {
		a.writeError(c, http.StatusUnauthorized, "unauthorized", "未登录或身份无效")
		return nil, false
	}
	if set == nil {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return nil, false
	}
	return set, true
}

// authorized enforces the coarse permission point for a single action.
func (a *UploadApi) authorized(c *gin.Context, action permissions.Action) bool {
	set, ok := a.resolveActor(c)
	if !ok {
		return false
	}
	if !set.Allows(action) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return false
	}
	return true
}

// authorizedAny enforces the OR-of-points permission for the limits endpoint:
// any one action in actions authorizes the request.
func (a *UploadApi) authorizedAny(c *gin.Context, actions []permissions.Action) bool {
	set, ok := a.resolveActor(c)
	if !ok {
		return false
	}
	for _, act := range actions {
		if set.Allows(act) {
			return true
		}
	}
	a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
	return false
}

// bindStore parses and validates the POST /admin/uploads shape (multipart file
// or base64 imgdata), returning the StoreInput and bytes. On failure it writes
// the appropriate error response and returns ok=false.
func (a *UploadApi) bindStore(c *gin.Context) (jobsupload.StoreInput, []byte, bool) {
	values, fileHeader, ok := a.readForm(c)
	if !ok {
		return jobsupload.StoreInput{}, nil, false
	}
	for k := range values {
		switch k {
		case "type", "mid", "rid", "thumb", "imgdata":
		default:
			a.writeInvalid(c)
			return jobsupload.StoreInput{}, nil, false
		}
	}

	typ, ok := values["type"]
	if !ok || typ == "" {
		a.writeInvalid(c)
		return jobsupload.StoreInput{}, nil, false
	}

	mid, rid, ok := parseReference(values)
	if !ok {
		a.writeInvalid(c)
		return jobsupload.StoreInput{}, nil, false
	}

	if v, present := values["thumb"]; present {
		if _, err := strconv.ParseBool(v); err != nil {
			a.writeInvalid(c)
			return jobsupload.StoreInput{}, nil, false
		}
	}

	imgdata, hasImgdata := values["imgdata"]
	hasFile := fileHeader != nil
	// v11: file 与 imgdata 恰好给一个（二者都无或都有 → validation_failed）。
	if hasFile == hasImgdata {
		a.writeInvalid(c)
		return jobsupload.StoreInput{}, nil, false
	}

	if hasFile {
		data, err := readFileHeader(fileHeader)
		if err != nil {
			a.writeInvalid(c)
			return jobsupload.StoreInput{}, nil, false
		}
		return jobsupload.StoreInput{Type: typ, Filename: fileHeader.Filename, MID: mid, RID: rid}, data, true
	}

	// base64 图片：仅 image/video_cover（v11 storeBase64Image），解码后复用
	// Store 的同一落地路径。
	if typ != jobsupload.TypeImage && typ != jobsupload.TypeVideoCover {
		a.writeServiceError(c, jobsupload.ErrTypeInvalid)
		return jobsupload.StoreInput{}, nil, false
	}
	data, ext, err := decodeImgdata(imgdata)
	if err != nil {
		a.writeInvalid(c)
		return jobsupload.StoreInput{}, nil, false
	}
	return jobsupload.StoreInput{Type: typ, Filename: "imgdata." + ext, MID: mid, RID: rid}, data, true
}

// bindPresign parses and validates the POST /admin/uploads/presign JSON body
// (allowed keys type/filename/content_type/size, mirroring
// AdminUploadPresignValidate). On failure it writes 422 validation_failed.
func (a *UploadApi) bindPresign(c *gin.Context) (jobsupload.PresignInput, bool) {
	values, ok := decodeJSONStringMap(c)
	if !ok {
		a.writeInvalid(c)
		return jobsupload.PresignInput{}, false
	}
	for k := range values {
		switch k {
		case "type", "filename", "content_type", "size":
		default:
			a.writeInvalid(c)
			return jobsupload.PresignInput{}, false
		}
	}

	typ, ok := values["type"]
	if !ok || typ == "" {
		a.writeInvalid(c)
		return jobsupload.PresignInput{}, false
	}
	filename, ok := values["filename"]
	if !ok || filename == "" || utf8.RuneCountInString(filename) > 255 {
		a.writeInvalid(c)
		return jobsupload.PresignInput{}, false
	}
	contentType, ok := values["content_type"]
	if !ok || contentType == "" || utf8.RuneCountInString(contentType) > 255 {
		a.writeInvalid(c)
		return jobsupload.PresignInput{}, false
	}
	sizeStr, ok := values["size"]
	if !ok {
		a.writeInvalid(c)
		return jobsupload.PresignInput{}, false
	}
	size, err := strconv.ParseInt(sizeStr, 10, 64)
	if err != nil || size <= 0 {
		a.writeInvalid(c)
		return jobsupload.PresignInput{}, false
	}
	return jobsupload.PresignInput{Type: typ, Filename: filename, ContentType: contentType, Size: size}, true
}

// bindFetchRemote parses and validates the POST /admin/uploads/fetch-remote
// JSON body (allowed keys url/mid/rid, mirroring AdminUploadFetchRemoteValidate;
// url shape-checked only — the SSRF security judgment is the service's).
func (a *UploadApi) bindFetchRemote(c *gin.Context) (string, int32, int64, bool) {
	values, ok := decodeJSONStringMap(c)
	if !ok {
		a.writeInvalid(c)
		return "", 0, 0, false
	}
	for k := range values {
		switch k {
		case "url", "mid", "rid":
		default:
			a.writeInvalid(c)
			return "", 0, 0, false
		}
	}

	rawURL, ok := values["url"]
	if !ok || rawURL == "" || utf8.RuneCountInString(rawURL) > 2048 || !validAbsoluteURL(rawURL) {
		a.writeInvalid(c)
		return "", 0, 0, false
	}

	mid, rid, ok := parseReference(values)
	if !ok {
		a.writeInvalid(c)
		return "", 0, 0, false
	}
	return rawURL, mid, rid, true
}

// readForm reads the request body as multipart form data (file + form fields),
// urlencoded form data, or a JSON object (imgdata path), returning the
// scalar form fields as strings plus the optional file part.
func (a *UploadApi) readForm(c *gin.Context) (map[string]string, *multipart.FileHeader, bool) {
	ct := c.ContentType()
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := c.Request.ParseMultipartForm(maxMultipartMemory); err != nil {
			a.writeInvalid(c)
			return nil, nil, false
		}
		values := make(map[string]string)
		for k, vs := range c.Request.MultipartForm.Value {
			if len(vs) > 0 {
				values[k] = vs[0]
			}
		}
		var fh *multipart.FileHeader
		if fhs := c.Request.MultipartForm.File["file"]; len(fhs) > 0 {
			fh = fhs[0]
		}
		return values, fh, true
	}

	if strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		if err := c.Request.ParseForm(); err != nil {
			a.writeInvalid(c)
			return nil, nil, false
		}
		values := make(map[string]string)
		for k, vs := range c.Request.PostForm {
			if len(vs) > 0 {
				values[k] = vs[0]
			}
		}
		return values, nil, true
	}

	values, ok := decodeJSONStringMap(c)
	if !ok {
		a.writeInvalid(c)
		return nil, nil, false
	}
	return values, nil, true
}

// limitsView builds the GET /admin/uploads/limits wire shape (v11
// ConfigService::uploadLimits).
func (a *UploadApi) limitsView() limitsView {
	cfg := a.config()
	return limitsView{
		ImageExts:         cfg.ImageExts,
		ImageMaxSize:      cfg.ImageMaxSize,
		VideoCoverExts:    cfg.VideoCoverExts,
		VideoCoverMaxSize: cfg.VideoCoverMaxSize,
		SubtitleExts:      cfg.SubtitleExts,
		SubtitleMaxSize:   cfg.SubtitleMaxSize,
		AttachmentExts:    cfg.AttachmentExts,
		AttachmentMaxSize: cfg.AttachmentMaxSize,
		MediaExts:         cfg.MediaExts,
		MediaMaxSize:      cfg.MediaMaxSize,
		PresignEnabled:    cfg.PresignEnabled,
		PresignMaxSize:    cfg.PresignMaxSize,
		RetainDays:        a.retainDays,
		ImageQuality:      cfg.ImageQuality,
		PublicURLPrefix:   a.publicPrefix,
	}
}

// writeServiceError maps the jobs/upload service sentinel errors to v11 machine
// codes and HTTP statuses, then emits the GVA code/data/msg envelope. Unknown
// errors (including ErrPresignerUnavailable) map to 500.
func (a *UploadApi) writeServiceError(c *gin.Context, err error) {
	switch jobsupload.Code(err) {
	case jobsupload.CodeTypeInvalid:
		a.writeError(c, http.StatusUnprocessableEntity, jobsupload.CodeTypeInvalid, "该上传类型不受支持")
	case jobsupload.CodeExtForbidden:
		a.writeError(c, http.StatusUnprocessableEntity, jobsupload.CodeExtForbidden, "该文件扩展名不在允许范围内")
	case jobsupload.CodeMimeMismatch:
		a.writeError(c, http.StatusUnprocessableEntity, jobsupload.CodeMimeMismatch, "文件内容与扩展名不符")
	case jobsupload.CodeImageRecodeFailed:
		a.writeError(c, http.StatusUnprocessableEntity, jobsupload.CodeImageRecodeFailed, "图片重编码失败，文件可能已损坏")
	case jobsupload.CodeTooLarge:
		a.writeError(c, http.StatusUnprocessableEntity, jobsupload.CodeTooLarge, "文件大小超过允许上限")
	case jobsupload.CodePresignDisabled:
		a.writeError(c, http.StatusForbidden, jobsupload.CodePresignDisabled, "尚未开启直传功能")
	case jobsupload.CodeRemoteBlocked:
		a.writeError(c, http.StatusUnprocessableEntity, jobsupload.CodeRemoteBlocked, "远程图片地址被安全策略拦截")
	case jobsupload.CodeRemoteFetchFailed:
		a.writeError(c, http.StatusUnprocessableEntity, jobsupload.CodeRemoteFetchFailed, "远程图片抓取失败，请稍后重试")
	default:
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
	}
}

// writeInvalid writes the 422 validation_failed envelope.
func (a *UploadApi) writeInvalid(c *gin.Context) {
	a.writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11 machine
// code kept in data.error and a correct HTTP status, so machine code and
// human-readable text stay separate (mirrors api/v1/schedules and jobs/backup).
func (a *UploadApi) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// limitsView is the GET /admin/uploads/limits wire shape (v11
// ConfigService::uploadLimits keys).
type limitsView struct {
	ImageExts         []string `json:"image_exts"`
	ImageMaxSize      int64    `json:"image_max_size"`
	VideoCoverExts    []string `json:"video_cover_exts"`
	VideoCoverMaxSize int64    `json:"video_cover_max_size"`
	SubtitleExts      []string `json:"subtitle_exts"`
	SubtitleMaxSize   int64    `json:"subtitle_max_size"`
	AttachmentExts    []string `json:"attachment_exts"`
	AttachmentMaxSize int64    `json:"attachment_max_size"`
	MediaExts         []string `json:"media_exts"`
	MediaMaxSize      int64    `json:"media_max_size"`
	PresignEnabled    bool     `json:"presign_enabled"`
	PresignMaxSize    int64    `json:"presign_max_size"`
	RetainDays        int      `json:"retain_days"`
	ImageQuality      int      `json:"image_quality"`
	PublicURLPrefix   string   `json:"public_url_prefix"`
}

// presignView is the POST /admin/uploads/presign wire shape (v11
// PresignService::presign return).
type presignView struct {
	URL       string            `json:"url"`
	Method    string            `json:"method"`
	Key       string            `json:"key"`
	Headers   map[string]string `json:"headers"`
	ExpiresIn int               `json:"expires_in"`
}

// annexView is the wire shape of one annex ledger row as returned by the upload
// endpoints (v11 AnnexService::storeOrReuse). `file` is the form-storage value
// (v10 $data['file'] = path); `url` (the public display address) and
// `remote_url` (the v10 upload-driver push) are not modelled by the Go service
// slice and are omitted — the disk public prefix is a wiring concern resolved
// by annex.Service.ResolveURL.
type annexView struct {
	ID           int64  `json:"id"`
	Disk         string `json:"disk"`
	Path         string `json:"path"`
	Hash         string `json:"hash"`
	Size         int64  `json:"size"`
	MIME         string `json:"mime"`
	Ext          string `json:"ext"`
	OriginalName string `json:"original_name"`
	MID          *int32 `json:"mid"`
	RID          *int64 `json:"rid"`
	CreatedAt    string `json:"created_at"`
	File         string `json:"file"`
}

// toAnnexView projects an annex.Record into the wire shape. Unreferenced rows
// (mid==0 / rid==0) emit null, matching v11's nullable reference columns.
func toAnnexView(r *annex.Record) annexView {
	v := annexView{
		ID:           r.ID,
		Disk:         r.Disk,
		Path:         r.Path,
		Hash:         r.Hash,
		Size:         r.Size,
		MIME:         r.MIME,
		Ext:          r.Ext,
		OriginalName: r.OriginalName,
		CreatedAt:    r.CreatedAt.Format(uploadTimeLayout),
		File:         r.Path,
	}
	if r.MID != 0 {
		mid := r.MID
		v.MID = &mid
	}
	if r.RID != 0 {
		rid := r.RID
		v.RID = &rid
	}
	return v
}

// parseReference validates the v11 mid/rid pair (requireWith + integer + mid
// whitelist + rid > 0) from a string-keyed map. Both present or both absent;
// absent yields (0, 0, true) = unreferenced.
func parseReference(values map[string]string) (int32, int64, bool) {
	midStr, hasMid := values["mid"]
	ridStr, hasRid := values["rid"]
	if hasMid != hasRid {
		return 0, 0, false
	}
	if !hasMid {
		return 0, 0, true
	}
	mid, err := strconv.Atoi(midStr)
	if err != nil || !allowedMids[int32(mid)] {
		return 0, 0, false
	}
	rid, err := strconv.ParseInt(ridStr, 10, 64)
	if err != nil || rid <= 0 {
		return 0, 0, false
	}
	return int32(mid), rid, true
}

// decodeImgdata parses the v11 imgdata data URI (data:image/<ext>;base64,...),
// returning the decoded bytes and the declared extension. A prefix mismatch or
// a base64 failure is an error.
func decodeImgdata(s string) ([]byte, string, error) {
	m := imgdataPrefixRe.FindStringSubmatch(s)
	if m == nil {
		return nil, "", errors.New("imgdata: bad data uri")
	}
	ext := strings.ToLower(m[1])
	payload := s[len(m[0]):]
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || len(data) == 0 {
		return nil, "", errors.New("imgdata: bad base64")
	}
	return data, ext, nil
}

// readFileHeader reads the multipart file bytes once and releases the part.
func readFileHeader(fh *multipart.FileHeader) ([]byte, error) {
	f, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// validAbsoluteURL reports whether raw is a syntactically valid absolute URL
// (scheme + host), mirroring v11's `url` validate rule. The scheme whitelist
// and the SSRF IP blacklist are the service's job, not this shape check.
func validAbsoluteURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	return true
}

// decodeJSONStringMap reads the request body as a JSON object (numbers kept as
// json.Number) and converts every value to a string scalar (string/number/bool
// only; null or a nested array/object is a shape error), matching v11's
// `(string)` casts of scalar form fields.
func decodeJSONStringMap(c *gin.Context) (map[string]string, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		s, ok := scalarString(v)
		if !ok {
			return nil, false
		}
		out[k] = s
	}
	return out, true
}

// scalarString converts a JSON scalar to its string form; null and non-scalar
// values are rejected.
func scalarString(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case json.Number:
		return t.String(), true
	case bool:
		return strconv.FormatBool(t), true
	default:
		return "", false
	}
}
