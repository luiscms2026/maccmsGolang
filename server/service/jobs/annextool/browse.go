package annextool

import (
	"context"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Roots are the two upload trees the browse service exposes (v11
// AnnexBrowseService::ROOTS): upload/ (v10 local dir migrated, object key =
// original relative path) and uploads/ (v11 UploadService::buildStorageKey).
var Roots = []string{"upload/", "uploads/"}

// DefaultMaxBrowseEntries is the per-level entry cap (v11 MAX_ENTRIES). The
// browse service truncates and sets truncated=true once this many dirs+files
// are listed.
const DefaultMaxBrowseEntries = 2000

// browsePathMaxBytes mirrors v11 PATH_MAX_BYTES.
const browsePathMaxBytes = 512

// pathSegmentRe rejects control characters and backslashes in a browse path.
var pathSegmentRe = regexp.MustCompile(`[\x00-\x1f\x7f\\]`)

// AnnexBrowseService lists the attachment object store one level at a time
// (v11 AnnexBrowseService::list / issue #834). The lister is bound to the
// default disk; the ledger supplies each file's annex row id.
type AnnexBrowseService struct {
	lister     ObjectLister
	ledger     Ledger
	maxEntries int
}

// NewBrowseService returns a browse service over lister and ledger with the
// v11 default entry cap.
func NewBrowseService(lister ObjectLister, ledger Ledger) *AnnexBrowseService {
	return &AnnexBrowseService{lister: lister, ledger: ledger, maxEntries: DefaultMaxBrowseEntries}
}

// NewBrowseServiceWithLimit returns a browse service with a custom entry cap
// (tests use it to exercise the truncated path).
func NewBrowseServiceWithLimit(lister ObjectLister, ledger Ledger, maxEntries int) *AnnexBrowseService {
	return &AnnexBrowseService{lister: lister, ledger: ledger, maxEntries: maxEntries}
}

// DirEntry is one sub-directory in a browse listing.
type DirEntry struct {
	Name string
	Path string
}

// FileEntry is one file in a browse listing.
type FileEntry struct {
	Name       string
	Path       string
	Size       int64
	ModifiedAt *time.Time
	AnnexID    *int64
}

// BrowseStats is the per-level tally (v10 stats: dir count, file count, sum of
// file bytes).
type BrowseStats struct {
	DirCount  int
	FileCount int
	TotalSize int64
}

// BrowseResult is one level of the browse listing.
type BrowseResult struct {
	Path      string
	Parent    *string
	Dirs      []DirEntry
	Files     []FileEntry
	Stats     BrowseStats
	Truncated bool
}

// List lists one level. path "" returns the two roots; otherwise path must be
// a valid upload-tree directory (see ValidBrowsePath). .htm/.html files are
// hidden (v10 index.htm placeholder), files are annotated with their annex
// ledger id, and entries are capped at the service's maxEntries with truncated
// set when the cap is hit.
func (s *AnnexBrowseService) List(ctx context.Context, path string) (BrowseResult, error) {
	if path == "" {
		var dirs []DirEntry
		for _, root := range Roots {
			ok, err := s.lister.DirExists(ctx, strings.TrimRight(root, "/"))
			if err != nil {
				return BrowseResult{}, err
			}
			if ok {
				dirs = append(dirs, DirEntry{Name: strings.TrimRight(root, "/"), Path: root})
			}
		}
		return BrowseResult{
			Path:   "",
			Parent: nil,
			Dirs:   dirs,
			Stats:  BrowseStats{DirCount: len(dirs)},
		}, nil
	}

	if !ValidBrowsePath(path) {
		return BrowseResult{}, ErrValidation
	}

	entries, err := s.lister.List(ctx, path)
	if err != nil {
		return BrowseResult{}, err
	}

	res := BrowseResult{Path: path, Parent: parentPath(path)}
	truncated := false
	for _, e := range entries {
		if len(res.Dirs)+len(res.Files) >= s.maxEntries {
			truncated = true
			break
		}
		if e.Dir {
			res.Dirs = append(res.Dirs, DirEntry{Name: e.Name, Path: e.Path})
			continue
		}
		if isHTMLName(e.Name) {
			continue
		}
		res.Files = append(res.Files, FileEntry{
			Name:       e.Name,
			Path:       e.Path,
			Size:       e.Size,
			ModifiedAt: e.ModifiedAt,
		})
		res.Stats.TotalSize += e.Size
	}
	res.Truncated = truncated
	res.Stats.DirCount = len(res.Dirs)
	res.Stats.FileCount = len(res.Files)

	if len(res.Files) > 0 {
		paths := make([]string, 0, len(res.Files))
		for _, f := range res.Files {
			paths = append(paths, f.Path)
		}
		rows, err := s.ledger.ListByPaths(ctx, paths)
		if err != nil {
			return BrowseResult{}, err
		}
		byPath := make(map[string]int64, len(rows))
		for _, r := range rows {
			byPath[r.Path] = r.ID
		}
		for i := range res.Files {
			if id, ok := byPath[res.Files[i].Path]; ok {
				res.Files[i].AnnexID = &id
			}
		}
	}

	sort.Slice(res.Dirs, func(i, j int) bool { return res.Dirs[i].Name < res.Dirs[j].Name })
	sort.Slice(res.Files, func(i, j int) bool { return res.Files[i].Name < res.Files[j].Name })
	return res, nil
}

// ValidBrowsePath reports whether path is a browseable upload-tree directory:
// starts with upload/ or uploads/, ends with "/", ≤512 bytes, no ".."/"."
// /empty segments, no backslash/control characters (v11
// AnnexBrowseService::assertValidPath).
func ValidBrowsePath(path string) bool {
	if len(path) > browsePathMaxBytes {
		return false
	}
	if !strings.HasSuffix(path, "/") {
		return false
	}
	if !strings.HasPrefix(path, "upload/") && !strings.HasPrefix(path, "uploads/") {
		return false
	}
	if pathSegmentRe.MatchString(path) {
		return false
	}
	for _, seg := range strings.Split(strings.TrimRight(path, "/"), "/") {
		if seg == "" || seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

// parentPath computes the parent directory (v11: substring up to the last "/"
// inclusive), or "" for a top-level tree.
func parentPath(path string) *string {
	trimmed := strings.TrimRight(path, "/")
	if !strings.Contains(trimmed, "/") {
		p := ""
		return &p
	}
	idx := strings.LastIndex(trimmed, "/")
	p := trimmed[:idx+1]
	return &p
}

// isHTMLName reports whether a file name should be hidden (v10 index.htm /
// index.html placeholder pages).
func isHTMLName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".htm") || strings.HasSuffix(lower, ".html")
}
