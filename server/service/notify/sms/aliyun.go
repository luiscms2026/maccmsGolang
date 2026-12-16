package sms

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// AliyunDriver sends through the Aliyun SendSms RPC endpoint, porting v11
// AliyunSmsDriver (app/common/service/sms/AliyunSmsDriver.php): classic RPC
// Signature Version 1.0 (HMAC-SHA1), GET request with signed query string.
// Success is judged by the response Code == "OK".
type AliyunDriver struct {
	http  HTTPClient
	now   func() time.Time
	nonce func() string
}

// NewAliyunDriver returns an AliyunDriver over http. now defaults to time.Now
// and nonce to a 16-byte crypto/rand hex string; tests may inject either for
// deterministic signatures.
func NewAliyunDriver(http HTTPClient) *AliyunDriver {
	return &AliyunDriver{
		http:  http,
		now:   time.Now,
		nonce: randomNonce,
	}
}

// aliyunEndpoint is AliyunSmsDriver::ENDPOINT.
const aliyunEndpoint = "https://dysmsapi.aliyuncs.com/"

// Send implements Driver.
func (d *AliyunDriver) Send(ctx context.Context, cfg SmsConfig, msg Message) error {
	params := map[string]string{
		"AccessKeyId":      cfg.AccessKeyID,
		"Action":           "SendSms",
		"Format":           "JSON",
		"PhoneNumbers":     msg.To,
		"RegionId":         "cn-hangzhou",
		"SignName":         cfg.SignName,
		"SignatureMethod":  "HMAC-SHA1",
		"SignatureNonce":   d.nonce(),
		"SignatureVersion": "1.0",
		"TemplateCode":     msg.TemplateCode,
		"TemplateParam":    jsonParams(msg.Params),
		"Timestamp":        d.now().UTC().Format("2006-01-02T15:04:05Z"),
		"Version":          "2017-05-25",
	}
	params["Signature"] = aliyunSign(params, cfg.AccessKeySecret)

	url := aliyunEndpoint + "?" + aliyunCanonicalize(params)

	resp, err := d.http.Get(ctx, url, nil)
	if err != nil {
		return err
	}

	var body struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &body); err != nil {
		return &NetworkError{
			Kind:       KindClientError,
			Message:    fmt.Sprintf("aliyun sms response not JSON: %s", resp.Body),
			StatusCode: resp.Status,
		}
	}
	if body.Code != "OK" {
		return &NetworkError{
			Kind:       KindClientError,
			Message:    fmt.Sprintf("aliyun sms failed Code=%s Message=%s", orUnknown(body.Code), body.Message),
			StatusCode: resp.Status,
		}
	}
	return nil
}

// aliyunCanonicalize ports AliyunSmsDriver::canonicalize: sort params by key,
// then rawurlencode both key and value and join with "&".
func aliyunCanonicalize(params map[string]string) string {
	keys := sortedKeys(params)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, rawurlencode(k)+"="+rawurlencode(params[k]))
	}
	return strings.Join(pairs, "&")
}

// aliyunSign ports AliyunSmsDriver::sign: GET&%2F&rawurlencode(canonicalize)
// signed with HMAC-SHA1 over secret+"&", base64-encoded.
func aliyunSign(params map[string]string, secret string) string {
	stringToSign := "GET&" + rawurlencode("/") + "&" + rawurlencode(aliyunCanonicalize(params))
	return hmacSHA1Base64(secret+"&", stringToSign)
}

// jsonParams renders the template variables as a JSON object (PHP
// json_encode($params, JSON_UNESCAPED_UNICODE)); Go's encoding/json escapes
// <, > and & for HTML safety, which is a superset of PHP's escaping and
// harmless for the provider's parameter blob.
func jsonParams(params map[string]string) string {
	b, err := json.Marshal(params)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// randomNonce returns 16 crypto-random bytes as 32 lowercase hex chars (PHP
// bin2hex(random_bytes(16))).
func randomNonce() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "00000000000000000000000000000000"
	}
	return hex.EncodeToString(b)
}

func orUnknown(s string) string {
	if s == "" {
		return "Unknown"
	}
	return s
}
