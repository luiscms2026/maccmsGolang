// Package t19 is the wave-6 cross-package verification slice for the D18
// 「优惠券有效期与使用门槛」 read-only module (server/service/points/coupon).
//
// It composes the coupon validity-window + usage-threshold primitives with the
// already-implemented D09 group-upgrade quotation (server/service/trade/upgrade)
// over real calls, reproducing the read-only tail of v11
// CouponService::computeVipDiscount:
//
//	status/window gate (coupon.WithinWindow) →
//	促销价优先 base price (upgrade.ResolvePrice) →
//	usage threshold + discount + zero-price rejection (coupon.ComputePrice).
//
// No rule is re-modeled and no new implementation is added here: the invariants
// live in the two service packages, and this slice only wires them together the
// way an integrator will when mounting the scene=vip coupon usage on top of the
// group-upgrade quotation. All data is synthetic; no database, cache, network or
// external service is touched.
//
// 待联调 (pending wiring, reported as blocking rather than fabricated):
//
//   - the coupon_user lookup / per_user / seq claim transaction (the claim
//     slice) is not built, so this slice cannot exercise "already claimed";
//   - the scene (all/vip) and scene=vip target (groups/longs JSON) match are
//     not implemented anywhere in Go yet (they need the admin write slice /
//     PaymentDriverRegistry / user_group), so this slice does not model them;
//   - the recharge (yuan) path — CouponService::priceRechargeOrder — belongs to
//     the trade pricing slice (server/service/trade/quote) and uses two-decimal
//     yuan arithmetic, not the integer-points threshold this package owns; it is
//     out of scope for the coupon points module and not composed here.
package t19
