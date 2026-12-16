package sms

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"
)

// TencentV5Driver sends through the Tencent legacy interface, porting v11
// TencentV5SmsDriver (app/common/service/sms/TencentV5SmsDriver.php, issue
// #712): POST https://yun.tim.qq.com/v5/tlssmssvr/sendsms?sdkappid=…&random=…,
// credentials appId + appKey, signature sha256("appkey=…&random=…&time=…&mobile=…").
// Success is judged by the response result === 0 — the v10 code checked
// ErrorCode (which the v5 response never carries), a bug not copied here.
type TencentV5Driver struct {
	http HTTPClient
	now  func() time.Time
	rand func() int
}

// NewTencentV5Driver returns a TencentV5Driver over http. now defaults to
// time.Now and rand to a 100000..999999 integer; tests inject either for
// deterministic signatures.
func NewTencentV5Driver(http HTTPClient) *TencentV5Driver {
	return &TencentV5Driver{http: http, now: time.Now, rand: randomV5}
}

// tencentV5URL is TencentV5SmsDriver::URL.
const tencentV5URL = "https://yun.tim.qq.com/v5/tlssmssvr/sendsms"

// tencentV5NationCode is TencentV5SmsDriver::NATION_CODE.
const tencentV5NationCode = "86"

// tencentV5Body is the JSON request body shape (TencentV5SmsDriver::sendWith).
type tencentV5Body struct {
	Tel    tencentV5Tel `json:"tel"`
	Sig    string       `json:"sig"`
	TplID  string       `json:"tpl_id"`
	Params []string     `json:"params"`
	Sign   string       `json:"sign"`
	Time   int64        `json:"time"`
	Extend string       `json:"extend"`
	Ext    string       `json:"ext"`
}

type tencentV5Tel struct {
	NationCode string `json:"nationcode"`
	Mobile     string `json:"mobile"`
}

// Send implements Driver.
func (d *TencentV5Driver) Send(ctx context.Context, cfg SmsConfig, msg Message) error {
	return d.sendWith(ctx, cfg, msg, d.rand(), d.now().Unix())
}

// sendWith is the testable form of send: random and time are caller-supplied
// (v10 getRandom() takes 100000..999999).
func (d *TencentV5Driver) sendWith(ctx context.Context, cfg SmsConfig, msg Message, random int, unixTime int64) error {
	sig := sha256hex("appkey=" + cfg.AppKey + "&random=" + strconv.Itoa(random) + "&time=" + strconv.FormatInt(unixTime, 10) + "&mobile=" + msg.To)

	body := tencentV5Body{
		Tel:    tencentV5Tel{NationCode: tencentV5NationCode, Mobile: msg.To},
		Sig:    sig,
		TplID:  msg.TemplateCode,
		Params: paramValues(msg.Params),
		Sign:   cfg.SignName,
		Time:   unixTime,
		Extend: "",
		Ext:    "",
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}

	url := tencentV5URL + "?sdkappid=" + rawurlencode(cfg.AppID) + "&random=" + strconv.Itoa(random)
	resp, err := d.http.Post(ctx, url, string(payload), map[string]string{"Content-Type": "application/json"})
	if err != nil {
		return err
	}

	var decoded struct {
		Result *int   `json:"result"`
		Errmsg string `json:"errmsg"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &decoded); err != nil {
		return &NetworkError{
			Kind:       KindClientError,
			Message:    fmt.Sprintf("tencent v5 sms response not JSON: %s", resp.Body),
			StatusCode: resp.Status,
		}
	}
	if decoded.Result != nil && *decoded.Result == 0 {
		return nil
	}
	result := "Unknown"
	if decoded.Result != nil {
		result = strconv.Itoa(*decoded.Result)
	}
	return &NetworkError{
		Kind:       KindClientError,
		Message:    fmt.Sprintf("tencent v5 sms failed result=%s errmsg=%s", result, decoded.Errmsg),
		StatusCode: resp.Status,
	}
}

// randomV5 returns an integer in 100000..999999 (v10 getRandom()).
func randomV5() int {
	// crypto/rand is the safe default; the service injects a deterministic one
	// in tests. A fixed upper/lower bound keeps the value in the documented
	// range regardless of the source.
	return 100000 + int(randInt64(900000))
}
