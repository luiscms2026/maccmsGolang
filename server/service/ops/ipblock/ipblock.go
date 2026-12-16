// Package ipblock implements the D15「IP 封禁」slice of the ops domain:
// IpBlockService (v11 app/common/service/security/IpBlockService.php).
//
// The pass/block decision (IsBlocked) reads only Valkey: the active-index set
// `security:ip_block:active_ids` plus one entry key `security:ip_block:<id>`
// per active block. The `ip_block` table is only for audit and management
// queries (List/Find) — it is never a fallback data source for the decision.
// When Valkey is unreachable, IsBlocked fails open (allows) and does not query
// the database: a site-wide middleware must never amplify a dependency failure
// into a full-site outage (取舍 5/6).
//
// A block is effective (生效) while `revoked_at IS NULL AND expires_at > now`;
// permanent blocks use the `expires_at` sentinel `9999-12-31 23:59:59`, which
// is always in the future and carries no Valkey TTL.
package ipblock

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

// Valkey keys and the permanent-expiry sentinel (v11 IpBlockService).
const (
	// ActiveSetKey is the Valkey set holding the string ids of active blocks.
	ActiveSetKey = "security:ip_block:active_ids"
	// EntryPrefix is the Valkey key prefix for one active block entry.
	EntryPrefix = "security:ip_block:"
	// PermanentExpiresAt is the expires_at sentinel for permanent blocks
	// (v11 IpBlockService::PERMANENT_EXPIRES_AT). It is always lexicographically
	// greater than any real datetime, so the `expires_at > now` comparison
	// naturally treats permanent blocks as never-expiring.
	PermanentExpiresAt = "9999-12-31 23:59:59"
	// DateTimeLayout mirrors v11 date('Y-m-d H:i:s'); the fixed-width layout
	// makes string comparison equal to chronological comparison.
	DateTimeLayout = "2006-01-02 15:04:05"
)

// Block sources (v11 IpBlockService::create validation).
const (
	SourceAuto   = "auto"
	SourceManual = "manual"
)

// DefaultDurationSeconds is the fallback block duration when create() is given
// neither a permanent flag nor an explicit duration (v11
// security.anomaly_block_duration_seconds default).
const DefaultDurationSeconds = 3600

// legacyEntrySource is the source assumed for an old Valkey entry that carries
// no source field (v11 IpBlockService::LEGACY_ENTRY_SOURCE).
const legacyEntrySource = SourceAuto

// Machine codes carried by this package's errors, matching the v11 error
// strings so a future HTTP adapter can map them 1:1 to status codes.
const (
	CodeValidationFailed = "validation_failed"
	CodeNotFound         = "not_found"
	CodeIPBlockSelf      = "ip_block_self"
)

// Sentinel errors. They are returned directly so callers can use errors.Is;
// the HTTP adapter maps them to v11 machine codes via Code.
var (
	// ErrValidationFailed is the base 422 rejection (invalid IP/CIDR, invalid
	// source, or permanent+duration given together).
	ErrValidationFailed = errors.New("ipblock: validation_failed")
	// ErrNotFound reports a missing ip_block row (revoke/find on unknown id).
	ErrNotFound = errors.New("ipblock: not_found")
	// ErrIPBlockSelf reports a manual block whose target matches the operator's
	// own IP (v11 ip_block_self guard).
	ErrIPBlockSelf = errors.New("ipblock: ip_block_self")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrIPBlockSelf):
		return CodeIPBlockSelf
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	default:
		return ""
	}
}

// BlockRow is one ip_block row: the persistent audit/management record.
// It is not the pass/block decision source (that is Valkey); it is the
// queriable event record (谁、何时、因何、封了谁、谁解封的).
type BlockRow struct {
	ID        int64   `gorm:"column:id;primaryKey;autoIncrement"`
	IPOrCIDR  string  `gorm:"column:ip_or_cidr"`
	Reason    string  `gorm:"column:reason"`
	Source    string  `gorm:"column:source"`
	CreatedBy string  `gorm:"column:created_by"`
	ExpiresAt string  `gorm:"column:expires_at"`
	RevokedAt *string `gorm:"column:revoked_at"`
	RevokedBy *string `gorm:"column:revoked_by"`
	CreatedAt string  `gorm:"column:created_at"`
}

// Permanent reports whether the row is a permanent block (expires_at is the
// sentinel value).
func (r BlockRow) Permanent() bool { return r.ExpiresAt == PermanentExpiresAt }

// Active reports whether the row is currently effective: not revoked and not
// expired. The permanent sentinel is always in the future, so a permanent,
// non-revoked row is always active.
func (r BlockRow) Active(now time.Time) bool {
	if r.RevokedAt != nil {
		return false
	}
	return r.ExpiresAt > now.Format(DateTimeLayout)
}

// BlockHit is the result of IsBlocked when ip matches an active block.
type BlockHit struct {
	ID     int64
	Reason string
	Source string
}

// valkeyEntry is the JSON value stored under security:ip_block:<id>.
type valkeyEntry struct {
	IPOrCIDR string `json:"ip_or_cidr"`
	Reason   string `json:"reason"`
	Source   string `json:"source"`
}

// IsValidIPOrCIDR reports whether entry is a syntactically valid bare IP or
// CIDR (v11 IpBlockService::isValidIpOrCidr): a bare IP must parse (inet_pton
// semantics, zoned IPv6 rejected); a CIDR must have a parsable subnet and a
// digits-only mask within the address-family bit length.
func IsValidIPOrCIDR(entry string) bool {
	if !strings.Contains(entry, "/") {
		_, ok := parseIP(entry)
		return ok
	}
	subnet, maskStr, ok := strings.Cut(entry, "/")
	if !ok {
		return false
	}
	addr, ok := parseIP(subnet)
	if !ok {
		return false
	}
	bits, err := strconv.Atoi(maskStr)
	if err != nil || bits < 0 {
		return false
	}
	return bits <= addrBitLen(addr)
}

// IPMatches reports whether ip falls inside entry (v11 ClientIp::ipMatches):
// a bare entry requires exact string equality; a CIDR entry requires same
// address family and the first `mask` bits of ip to equal the subnet's.
func IPMatches(ip, entry string) bool {
	if !strings.Contains(entry, "/") {
		return ip == entry
	}
	subnet, maskStr, _ := strings.Cut(entry, "/")

	ipAddr, ok := parseIP(ip)
	if !ok {
		return false
	}
	subnetAddr, ok := parseIP(subnet)
	if !ok {
		return false
	}
	// Same address family required (v11 strlen(inet_pton) equality). A 4-in-6
	// address is a 16-byte IPv6 address to netip, matching inet_pton's output.
	if ipAddr.Is4() != subnetAddr.Is4() {
		return false
	}
	bits, err := strconv.Atoi(maskStr)
	if err != nil || bits < 0 || bits > addrBitLen(subnetAddr) {
		return false
	}
	return netip.PrefixFrom(subnetAddr, bits).Contains(ipAddr)
}

// addrBitLen returns the bit length of the address family (32 for IPv4, 128
// for IPv6), mirroring strlen(inet_pton(...))*8.
func addrBitLen(a netip.Addr) int {
	if a.Is6() && !a.Is4() {
		return 128
	}
	return 32
}

// parseIP parses s as a bare IP address, rejecting zoned IPv6 (v11 inet_pton
// does not accept scoped addresses).
func parseIP(s string) (netip.Addr, bool) {
	addr, err := netip.ParseAddr(s)
	if err != nil || addr.Zone() != "" {
		return netip.Addr{}, false
	}
	return addr, true
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
