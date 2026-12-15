// D01 `config.pay` scope: the 40-key / 8-sensitive payment configuration
// schema (A02 支付仅配置). Evidence: docs/reference/raw/payment-fields.tsv and
// v11 app/common/service/ConfigService.php:1890–2018. Gateway URL defaults are
// non-secret public protocol constants, not credentials. This package only
// declares and validates the schema; it never drives payments, callbacks or
// order-state changes.
package settings

// numPtr returns a pointer to v for Field Min/Max bounds.
func numPtr(v float64) *float64 { return &v }

// PayScope returns the `pay` config scope definition, keyed in v11 definition
// order so admin output is stable. It declares exactly 40 fields, 8 of which
// are secret (masked on admin read; mask/empty write keeps the stored value).
//
// Type mapping follows docs/reference/raw/payment.md §九.1: enum→枚举校验,
// url→URL 格式, int/decimal→数值范围, string/multiline_string→长度上限. The
// two PEM keys (alipay_private_key/alipay_public_key) are `multiline_string`
// in v11 but map to TypeString here — the Go acceptance only requires the
// length limit (4096) and this validator accepts newlines for any string.
func PayScope() *Scope {
	return NewScope("pay",
		// 总开关与回落
		Field{Name: "enabled", Type: TypeBool, Default: true},
		Field{Name: "driver", Type: TypeEnum, Enum: []string{"alipay", "weixin", "codepay", "epay", "jeepay", "zhapay"}, Default: "alipay"},
		Field{Name: "min", Type: TypeDecimal, Min: numPtr(0), Default: float64(10)},
		Field{Name: "scale", Type: TypeInt, Min: numPtr(1), Default: int64(1)},
		Field{Name: "card_url", Type: TypeURL, MaxLen: 255, Default: ""},

		// 支付宝
		Field{Name: "alipay_mode", Type: TypeEnum, Enum: []string{"openapi", "mapi"}, Default: "openapi"},
		Field{Name: "alipay_app_id", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "alipay_private_key", Type: TypeString, MaxLen: 4096, Secret: true, Default: ""},
		Field{Name: "alipay_public_key", Type: TypeString, MaxLen: 4096, Secret: true, Default: ""},
		Field{Name: "alipay_gateway_url", Type: TypeURL, MaxLen: 255, Default: "https://openapi.alipay.com/gateway.do"},
		Field{Name: "alipay_mapi_account", Type: TypeString, MaxLen: 128, Default: ""},
		Field{Name: "alipay_mapi_key", Type: TypeString, MaxLen: 128, Secret: true, Default: ""},

		// 微信
		Field{Name: "weixin_app_id", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "weixin_mch_id", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "weixin_api_key", Type: TypeString, MaxLen: 128, Secret: true, Default: ""},
		Field{Name: "weixin_gateway_url", Type: TypeURL, MaxLen: 255, Default: "https://api.mch.weixin.qq.com/pay/unifiedorder"},

		// 码支付
		Field{Name: "codepay_app_id", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "codepay_secret", Type: TypeString, MaxLen: 128, Secret: true, Default: ""},
		Field{Name: "codepay_gateway_url", Type: TypeURL, MaxLen: 255, Default: "https://api.xiuxiu888.com/creat_order/"},
		Field{Name: "codepay_pay_type", Type: TypeString, MaxLen: 255, Default: "1,2"},
		Field{Name: "codepay_act", Type: TypeString, MaxLen: 4, Default: "0"},

		// 易支付
		Field{Name: "epay_app_id", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "epay_secret", Type: TypeString, MaxLen: 128, Secret: true, Default: ""},
		Field{Name: "epay_gateway_url", Type: TypeURL, MaxLen: 255, Default: ""},
		Field{Name: "epay_pay_type", Type: TypeString, MaxLen: 20, Default: ""},

		// JeePay
		Field{Name: "jeepay_app_id", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "jeepay_mch_no", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "jeepay_secret", Type: TypeString, MaxLen: 128, Secret: true, Default: ""},
		Field{Name: "jeepay_gateway_url", Type: TypeURL, MaxLen: 255, Default: ""},
		Field{Name: "jeepay_way_codes", Type: TypeString, MaxLen: 255, Default: "ALI_WAP"},
		Field{Name: "jeepay_verify_ssl", Type: TypeBool, Default: true},

		// 幻兮支付
		Field{Name: "zhapay_app_id", Type: TypeString, MaxLen: 64, Default: ""},
		Field{Name: "zhapay_secret", Type: TypeString, MaxLen: 128, Secret: true, Default: ""},
		Field{Name: "zhapay_gateway_url", Type: TypeURL, MaxLen: 255, Default: "https://www.zhapay.com/mapay.html"},
		Field{Name: "zhapay_pay_type", Type: TypeString, MaxLen: 255, Default: "1,2"},
		Field{Name: "zhapay_settle_mode", Type: TypeString, MaxLen: 4, Default: "2"},

		// 回调/卡密限频
		Field{Name: "notify_rate_max", Type: TypeInt, Min: numPtr(0), Default: int64(0)},
		Field{Name: "notify_rate_window", Type: TypeInt, Min: numPtr(1), Default: int64(60)},
		Field{Name: "card_redeem_rate_max", Type: TypeInt, Min: numPtr(0), Default: int64(0)},
		Field{Name: "card_redeem_rate_window", Type: TypeInt, Min: numPtr(1), Default: int64(60)},
	)
}
