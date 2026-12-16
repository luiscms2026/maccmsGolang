package sms

// This file ports v11 SmsDriverRegistry (app/common/service/sms/
// SmsDriverRegistry.php): the single source of truth for which config.sms.driver
// values may be sent. A driver is located by an explicit match in
// Service.resolveDriver — never by assembling a type name from the config
// value — so a corrupted config cannot cause arbitrary instantiation. Adding a
// future driver means adding one constant here and one match arm, with no
// change to callers.

// Registered driver codes for config.sms.driver.
const (
	// DriverAliyun is the Aliyun RPC driver (dysmsapi.aliyuncs.com, HMAC-SHA1).
	DriverAliyun = "aliyun"
	// DriverTencent is the Tencent Cloud API v3 driver
	// (sms.tencentcloudapi.com, TC3-HMAC-SHA256).
	DriverTencent = "tencent"
	// DriverTencentV5 is the Tencent legacy interface driver (issue #712,
	// yun.tim.qq.com/v5, appid+appkey sha256 signature).
	DriverTencentV5 = "tencent_v5"
)

// drivers is SmsDriverRegistry::DRIVERS, in the registry's declaration order.
var drivers = []string{DriverAliyun, DriverTencent, DriverTencentV5}

// isRegistered reports whether driver is one of the registered codes
// (SmsDriverRegistry::isRegistered).
func isRegistered(driver string) bool {
	for _, d := range drivers {
		if d == driver {
			return true
		}
	}
	return false
}

// Registered verification scenes (SmsService::VERIFY_SCENES). A scene outside
// this set is rejected with validation_failed before any rate limit, write or
// enqueue.
const (
	SceneRegister     = "register"
	SceneBind         = "bind"
	SceneFindPassword = "find_password"
)

// verifyScenes is SmsService::VERIFY_SCENES.
var verifyScenes = map[string]struct{}{
	SceneRegister:     {},
	SceneBind:         {},
	SceneFindPassword: {},
}

// isVerifyScene reports whether scene is one of the registered verification
// scenes.
func isVerifyScene(scene string) bool {
	_, ok := verifyScenes[scene]
	return ok
}
