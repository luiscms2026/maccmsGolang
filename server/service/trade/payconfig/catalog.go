package payconfig

import (
	"regexp"
	"sort"
	"strings"
)

// displayNames is the channel -> user-facing label table for the frontend
// pay-config view (v11 PayConfigService::DISPLAY_NAMES). Keys are the channel
// codes; values are display strings only — no credential data is ever attached
// to a channel row.
var displayNames = map[string]string{
	"alipay":  "支付宝",
	"codepay": "码支付",
	"epay":    "易支付",
	"jeepay":  "PGpay",
	"weixin":  "微信",
	"zhapay":  "幻兮",
}

// payTypeKeys maps the channels that expose sub-channels to the config.pay key
// holding their comma-separated allowed list (v11
// PayChannelCatalog::PAY_TYPE_KEYS).
var payTypeKeys = map[string]string{
	"codepay": "codepay_pay_type",
	"zhapay":  "zhapay_pay_type",
	"jeepay":  "jeepay_way_codes",
}

// payTypeLabels is the built-in sub-channel label table (v11
// PayChannelCatalog::PAY_TYPE_LABELS), used as the fallback when the operator
// has not supplied a custom label on the right side of `code=name`.
var payTypeLabels = map[string]map[string][2]string{
	"codepay": {
		"1": {"支付宝", "Alipay"},
		"2": {"QQ钱包", "QQ Wallet"},
		"3": {"微信", "WeChat"},
	},
	"zhapay": {
		"1": {"微信", "WeChat"},
		"2": {"支付宝", "Alipay"},
	},
	"jeepay": {
		"ALI_WAP":    {"支付宝H5", "Alipay H5"},
		"ALI_QR":     {"支付宝扫码", "Alipay QR"},
		"WX_H5":      {"微信H5", "WeChat H5"},
		"WX_NATIVE":  {"微信扫码", "WeChat Native"},
		"USDT_TRC20": {"USDT-TRC20", "USDT-TRC20"},
	},
}

// langKeyRe matches a language-pack key on the right side of `code=right`
// (v11 PayTypeSelector::LANG_KEY_PATTERN: lowercase start, at least one
// underscore-separated segment).
var langKeyRe = regexp.MustCompile(`^[a-z][a-z0-9]*(?:_[a-z0-9]+)+$`)

// isReady reports whether a channel's required credentials are configured
// (v11 PayChannelCatalog::isReady). It only reads values for the readiness
// check; nothing it reads is ever returned to the frontend. Secret fields are
// checked for non-emptiness only, matching v11's trim() !== ” predicate.
func isReady(channel string, cfg map[string]any) bool {
	t := func(key string) bool {
		return strings.TrimSpace(strValue(cfg[key])) != ""
	}
	switch channel {
	case "alipay":
		if strValue(cfg["alipay_mode"]) == "mapi" {
			return t("alipay_app_id") && t("alipay_mapi_account") && t("alipay_mapi_key")
		}
		return t("alipay_app_id") && t("alipay_private_key") && t("alipay_public_key")
	case "weixin":
		return t("weixin_app_id") && t("weixin_mch_id") && t("weixin_api_key")
	case "epay":
		return t("epay_gateway_url") && t("epay_app_id") && t("epay_secret")
	case "codepay":
		return t("codepay_app_id") && t("codepay_secret")
	case "zhapay":
		return t("zhapay_app_id") && t("zhapay_secret")
	case "jeepay":
		return t("jeepay_gateway_url") && t("jeepay_mch_no") && t("jeepay_app_id") && t("jeepay_secret")
	default:
		return false
	}
}

// sortedChannelKeys returns the channel codes in ascending order (v11
// PayChannelCatalog::methods sorts the NAMES keys).
func sortedChannelKeys() []string {
	keys := make([]string, 0, len(displayNames))
	for k := range displayNames {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// payTypes builds the public `pay_types` list: ready channels in ascending key
// order, with sub-types for codepay/zhapay/jeepay. It carries display info
// only — the readiness check reads secret/merchant/gateway values internally
// but never returns them.
func payTypes(cfg map[string]any) []PayType {
	out := make([]PayType, 0, len(displayNames))
	for _, code := range sortedChannelKeys() {
		if !isReady(code, cfg) {
			continue
		}
		row := PayType{Code: code, Name: displayNames[code], Icon: ""}
		if key, ok := payTypeKeys[code]; ok {
			row.SubTypes = subTypes(code, strValue(cfg[key]))
		}
		out = append(out, row)
	}
	return out
}

// payTypeEntry is one parsed item of an allowed-list string.
type payTypeEntry struct {
	code     string
	label    string
	labelKey string
}

// payTypeEntries parses a comma-separated allowed list into
// {code, label, label_key} entries (v11 PayTypeSelector::entries). Each item
// is `code` or `code=right`; a language-pack key on the right fills label_key,
// anything else fills label. Blank codes and duplicate codes (first wins) are
// dropped, and both sides are trimmed.
func payTypeEntries(configured string) []payTypeEntry {
	var out []payTypeEntry
	seen := make(map[string]bool)
	for _, item := range strings.Split(configured, ",") {
		code := item
		right := ""
		if i := strings.IndexByte(item, '='); i >= 0 {
			code = item[:i]
			right = item[i+1:]
		}
		code = strings.TrimSpace(code)
		right = strings.TrimSpace(right)
		if code == "" || seen[code] {
			continue
		}
		seen[code] = true
		e := payTypeEntry{code: code}
		if langKeyRe.MatchString(right) {
			e.labelKey = right
		} else {
			e.label = right
		}
		out = append(out, e)
	}
	return out
}

// subTypes builds the public sub_types for a channel: the allowed-list entries
// mapped to {value, label, label_key}, with the built-in label (or the code
// itself) as the fallback when the operator supplied no literal name (v11
// PayChannelCatalog::methods + PayConfigService::get sub_types mapping).
func subTypes(code, configured string) []PaySubType {
	entries := payTypeEntries(configured)
	if len(entries) == 0 {
		return nil
	}
	labels := payTypeLabels[code]
	out := make([]PaySubType, 0, len(entries))
	for _, e := range entries {
		label := e.label
		if label == "" {
			if pair, ok := labels[e.code]; ok {
				label = pair[0]
			} else {
				label = e.code
			}
		}
		out = append(out, PaySubType{Value: e.code, Label: label, LabelKey: e.labelKey})
	}
	return out
}
