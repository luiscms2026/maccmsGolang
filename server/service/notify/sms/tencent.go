package sms

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TencentDriver sends through the Tencent Cloud API v3 SendSms endpoint,
// porting v11 TencentSmsDriver (app/common/service/sms/TencentSmsDriver.php):
// TC3-HMAC-SHA256 signature, public params in the query string and headers,
// GET request. Success is judged by no Response.Error and
// Response.SendStatusSet[0].Code == "Ok".
type TencentDriver struct {
	http HTTPClient
	now  func() time.Time
}

// NewTencentDriver returns a TencentDriver over http. now defaults to time.Now;
// tests may inject it for deterministic timestamps.
func NewTencentDriver(http HTTPClient) *TencentDriver {
	return &TencentDriver{http: http, now: time.Now}
}

// Tencent Cloud API v3 constants (TencentSmsDriver).
const (
	tencentHost      = "sms.tencentcloudapi.com"
	tencentService   = "sms"
	tencentVersion   = "2021-01-11"
	tencentAction    = "SendSms"
	tencentRegion    = "ap-guangzhou"
	tencentAlgorithm = "TC3-HMAC-SHA256"
)

// Send implements Driver.
func (d *TencentDriver) Send(ctx context.Context, cfg SmsConfig, msg Message) error {
	timestamp := d.now().Unix()

	business := map[string]string{
		"Action":           tencentAction,
		"PhoneNumberSet.0": msg.To,
		"Region":           tencentRegion,
		"SignName":         cfg.SignName,
		"SmsSdkAppId":      cfg.AppID,
		"TemplateId":       msg.TemplateCode,
		"Timestamp":        strconv.FormatInt(timestamp, 10),
		"Version":          tencentVersion,
	}
	for i, v := range paramValues(msg.Params) {
		business["TemplateParamSet."+strconv.Itoa(i)] = v
	}

	canonicalQuery := tencentCanonicalize(business)
	authorization := tencentAuthorization(cfg, canonicalQuery, timestamp)

	headers := map[string]string{
		"Authorization":  authorization,
		"Content-Type":   "application/x-www-form-urlencoded",
		"Host":           tencentHost,
		"X-TC-Action":    tencentAction,
		"X-TC-Timestamp": strconv.FormatInt(timestamp, 10),
		"X-TC-Version":   tencentVersion,
		"X-TC-Region":    tencentRegion,
	}

	url := "https://" + tencentHost + "/?" + canonicalQuery

	resp, err := d.http.Get(ctx, url, headers)
	if err != nil {
		return err
	}

	var body struct {
		Response struct {
			Error struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
			SendStatusSet []struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"SendStatusSet"`
		} `json:"Response"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &body); err != nil {
		return &NetworkError{
			Kind:       KindClientError,
			Message:    fmt.Sprintf("tencent sms response not JSON: %s", resp.Body),
			StatusCode: resp.Status,
		}
	}
	if body.Response.Error.Code != "" {
		return &NetworkError{
			Kind:       KindClientError,
			Message:    fmt.Sprintf("tencent sms failed Code=%s Message=%s", orUnknown(body.Response.Error.Code), body.Response.Error.Message),
			StatusCode: resp.Status,
		}
	}
	if len(body.Response.SendStatusSet) == 0 || body.Response.SendStatusSet[0].Code != "Ok" {
		code := "Unknown"
		msgText := ""
		if len(body.Response.SendStatusSet) > 0 {
			code = orUnknown(body.Response.SendStatusSet[0].Code)
			msgText = body.Response.SendStatusSet[0].Message
		}
		return &NetworkError{
			Kind:       KindClientError,
			Message:    fmt.Sprintf("tencent sms failed Code=%s Message=%s", code, msgText),
			StatusCode: resp.Status,
		}
	}
	return nil
}

// tencentCanonicalize ports TencentSmsDriver::canonicalize: sort params by key,
// then rawurlencode only the value (keys are fixed alphanumeric dotted forms)
// and join with "&".
func tencentCanonicalize(params map[string]string) string {
	keys := sortedKeys(params)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, k+"="+rawurlencode(params[k]))
	}
	return strings.Join(pairs, "&")
}

// tencentAuthorization ports TencentSmsDriver::authorization: the TC3-HMAC-SHA256
// signature with an empty request body (GET), content-type/host in the signed
// headers.
func tencentAuthorization(cfg SmsConfig, canonicalQuery string, timestamp int64) string {
	date := time.Unix(timestamp, 0).UTC().Format("2006-01-02")

	canonicalHeaders := "content-type:application/x-www-form-urlencoded\nhost:" + tencentHost + "\n"
	signedHeaders := "content-type;host"
	hashedPayload := sha256hex("")

	canonicalRequest := "GET\n/\n" + canonicalQuery + "\n" + canonicalHeaders + "\n" + signedHeaders + "\n" + hashedPayload

	credentialScope := date + "/" + tencentService + "/tc3_request"
	stringToSign := tencentAlgorithm + "\n" + strconv.FormatInt(timestamp, 10) + "\n" + credentialScope + "\n" + sha256hex(canonicalRequest)

	secretDate := hmacSHA256([]byte("TC3"+cfg.AccessKeySecret), date)
	secretService := hmacSHA256(secretDate, tencentService)
	secretSigning := hmacSHA256(secretService, "tc3_request")
	signature := hmacSHA256Hex(secretSigning, stringToSign)

	return tencentAlgorithm + " Credential=" + cfg.AccessKeyID + "/" + credentialScope +
		", SignedHeaders=" + signedHeaders + ", Signature=" + signature
}
