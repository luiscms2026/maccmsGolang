// CMS admin settings: `pay` scope field schema (v11 `config.pay`, 40 fields,
// 8 secret). Pure data, no requests. Field descriptors drive the generic form
// in index.vue and the pure logic in formLogic.js.
//
// Types / defaults / max / min mirror the read-only reference
// app/common/service/ConfigService.php:1890-2018. Values are synthetic only.

import { FIELD_TYPE } from './formLogic.js'

const { STRING, MULTILINE, URL, ENUM, BOOL, INT, DECIMAL } = FIELD_TYPE

// The 6 payment channel keys, in v11 PaymentDriverRegistry order.
export const PAY_DRIVERS = ['alipay', 'weixin', 'codepay', 'epay', 'jeepay', 'zhapay']

// The 8 sensitive keys; read returns SECRET_MASK, mask/empty write keeps the
// stored value.
export const PAY_SECRET_KEYS = [
  'alipay_private_key',
  'alipay_public_key',
  'alipay_mapi_key',
  'weixin_api_key',
  'codepay_secret',
  'epay_secret',
  'jeepay_secret',
  'zhapay_secret'
]

// payFields is the authoritative whitelist for the `pay` scope. Order is
// preserved for stable rendering/output.
export const payFields = [
  // 通用
  { name: 'enabled', label: '支付总开关', type: BOOL, default: true },
  { name: 'driver', label: '默认支付渠道', type: ENUM, enum: PAY_DRIVERS, default: 'alipay' },
  { name: 'min', label: '最小充值金额(元)', type: DECIMAL, min: 0, default: 10 },
  { name: 'scale', label: '1元兑换积分', type: INT, min: 1, default: 1 },
  { name: 'card_url', label: '卡密购买外链', type: URL, maxLen: 255, default: '' },

  // 支付宝
  { name: 'alipay_mode', label: '支付宝协议', type: ENUM, enum: ['openapi', 'mapi'], default: 'openapi' },
  { name: 'alipay_app_id', label: '支付宝应用ID/合作方', type: STRING, maxLen: 64, default: '' },
  { name: 'alipay_private_key', label: '支付宝应用私钥', type: MULTILINE, secret: true, maxLen: 4096, default: '' },
  { name: 'alipay_public_key', label: '支付宝公钥', type: MULTILINE, secret: true, maxLen: 4096, default: '' },
  { name: 'alipay_gateway_url', label: '支付宝网关', type: URL, maxLen: 255, default: 'https://openapi.alipay.com/gateway.do' },
  { name: 'alipay_mapi_account', label: '支付宝MAPI收款账号', type: STRING, maxLen: 128, default: '' },
  { name: 'alipay_mapi_key', label: '支付宝MAPI密钥', type: STRING, secret: true, maxLen: 128, default: '' },

  // 微信
  { name: 'weixin_app_id', label: '微信应用ID', type: STRING, maxLen: 64, default: '' },
  { name: 'weixin_mch_id', label: '微信商户号', type: STRING, maxLen: 64, default: '' },
  { name: 'weixin_api_key', label: '微信API密钥', type: STRING, secret: true, maxLen: 128, default: '' },
  { name: 'weixin_gateway_url', label: '微信网关', type: URL, maxLen: 255, default: 'https://api.mch.weixin.qq.com/pay/unifiedorder' },

  // 码支付
  { name: 'codepay_app_id', label: '码支付应用ID', type: STRING, maxLen: 64, default: '' },
  { name: 'codepay_secret', label: '码支付密钥', type: STRING, secret: true, maxLen: 128, default: '' },
  { name: 'codepay_gateway_url', label: '码支付网关', type: URL, maxLen: 255, default: 'https://api.xiuxiu888.com/creat_order/' },
  { name: 'codepay_pay_type', label: '码支付允许子渠道', type: STRING, maxLen: 255, default: '1,2' },
  { name: 'codepay_act', label: '码支付模式', type: STRING, maxLen: 4, default: '0' },

  // 易支付
  { name: 'epay_app_id', label: '易支付应用ID', type: STRING, maxLen: 64, default: '' },
  { name: 'epay_secret', label: '易支付密钥', type: STRING, secret: true, maxLen: 128, default: '' },
  { name: 'epay_gateway_url', label: '易支付网关', type: URL, maxLen: 255, default: '' },
  { name: 'epay_pay_type', label: '易支付支付类型', type: STRING, maxLen: 20, default: '' },

  // PGpay (jeepay)
  { name: 'jeepay_app_id', label: 'PGpay应用ID', type: STRING, maxLen: 64, default: '' },
  { name: 'jeepay_mch_no', label: 'PGpay商户号', type: STRING, maxLen: 64, default: '' },
  { name: 'jeepay_secret', label: 'PGpay密钥', type: STRING, secret: true, maxLen: 128, default: '' },
  { name: 'jeepay_gateway_url', label: 'PGpay网关', type: URL, maxLen: 255, default: '' },
  { name: 'jeepay_way_codes', label: 'PGpay允许支付方式', type: STRING, maxLen: 255, default: 'ALI_WAP' },
  { name: 'jeepay_verify_ssl', label: 'PGpay校验TLS', type: BOOL, default: true },

  // 幻兮支付
  { name: 'zhapay_app_id', label: '幻兮支付应用ID', type: STRING, maxLen: 64, default: '' },
  { name: 'zhapay_secret', label: '幻兮支付密钥', type: STRING, secret: true, maxLen: 128, default: '' },
  { name: 'zhapay_gateway_url', label: '幻兮支付网关', type: URL, maxLen: 255, default: 'https://www.zhapay.com/mapay.html' },
  { name: 'zhapay_pay_type', label: '幻兮允许子渠道', type: STRING, maxLen: 255, default: '1,2' },
  { name: 'zhapay_settle_mode', label: '幻兮结算模式', type: STRING, maxLen: 4, default: '2' },

  // 限频
  { name: 'notify_rate_max', label: '回调限频次数', type: INT, min: 0, default: 0 },
  { name: 'notify_rate_window', label: '回调限频窗口(秒)', type: INT, min: 1, default: 60 },
  { name: 'card_redeem_rate_max', label: '卡密核销限频次数', type: INT, min: 0, default: 0 },
  { name: 'card_redeem_rate_window', label: '卡密核销窗口(秒)', type: INT, min: 1, default: 60 }
]

// defaultsFor returns the default draft for a scope: every field's default
// value, keyed by name. Used to seed the form when no values are injected.
export function defaultsFor(fields) {
  const out = {}
  for (const field of fields) {
    out[field.name] = field.default
  }
  return out
}
