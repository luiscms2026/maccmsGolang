// Package t43 is the D08 "in-site contact binding transfer + failure rollback"
// cross-package integration slice. The binding rules themselves live in
// service/member/binding and are treated as read-only here: this package only
// imports the exported API and wires it the way an integrator will when
// mounting the v11 user-bind/unbind/send-code routes, then drives full
// scenarios over a synthetic in-memory store.
//
// Because the unit tests already pin each rule in isolation, this slice does
// not re-model them. It verifies the three things only a cross-package
// consumer can observe:
//
//   - the exported ports (PasswordVerifier, RateLimiter, CodeVerifier,
//     CodeSender, EmailHosts, Store/Tx) are sufficient to compose the whole
//     flow, and the composed transfer is atomic across two members;
//   - a Bind that fails only at the persistence write rolls back both parties
//     (the v11 transfer is a clear-then-write in one transaction);
//   - the v11 verification order survives composition: limiter -> current
//     password -> channel -> format -> host policy -> code, with unbind being
//     channel -> password.
//
// All data is synthetic; no database, cache, network or real credential is
// involved.
package t43

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/binding"
)

const (
	synPassword = "pw-123"
	heldPhone   = "13800138000"
	heldEmail   = "target@example.com"
)

// recorder logs every port invocation in call order so a test can assert the
// full cross-port sequence, which in-package unit tests (pairwise checks) do
// not observe.
type recorder struct {
	mu    sync.Mutex
	steps []string
}

func (r *recorder) add(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.steps = append(r.steps, fmt.Sprintf(format, args...))
}

func (r *recorder) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, len(r.steps))
	copy(out, r.steps)
	return out
}

// pwdVerifier is a PasswordVerifier that records the submitted plaintext and
// accepts exactly one known password.
type pwdVerifier struct {
	rec      *recorder
	accepted string
}

func (p pwdVerifier) Verify(password, hash string) bool {
	p.rec.add("pwd:%s", password)
	return password == p.accepted
}

// rateLimiter is a RateLimiter that records the window domain/identity and
// returns a configurable exhaustion error.
type rateLimiter struct {
	rec *recorder
	err error
}

func (l rateLimiter) Assert(domain, identity string, max, window int) error {
	l.rec.add("limit:%s:%s", domain, identity)
	return l.err
}

// codeVerifier is a CodeVerifier that records the (channel,target,code) triple
// and accepts only the triples registered as valid.
type codeVerifier struct {
	rec   *recorder
	valid map[string]bool
	err   error
}

func (c codeVerifier) VerifyCode(channel, target, code string) error {
	c.rec.add("code:%s:%s:%s", channel, target, code)
	if c.valid[channel+"|"+target+"|"+code] {
		return nil
	}
	if c.err != nil {
		return c.err
	}
	return errors.New("invalid code")
}

// codeSender is a CodeSender that records enqueues and returns a configurable
// error.
type codeSender struct {
	rec *recorder
	err error
}

func (s codeSender) EnqueueCode(channel, target string) error {
	s.rec.add("send:%s:%s", channel, target)
	return s.err
}

// newSvc builds a Service over a seeded MemoryStore with the given ports. nil
// ports fall back to the binding package's safe defaults.
func newSvc(seed []binding.MemoryUser, pwd binding.PasswordVerifier, lim binding.RateLimiter, codes binding.CodeVerifier, sender binding.CodeSender, hosts binding.EmailHosts) (*binding.Service, *binding.MemoryStore) {
	st := binding.NewMemoryStore(seed...)
	return binding.New(st, pwd, lim, codes, sender, hosts), st
}

func mustEqualSteps(t *testing.T, got []string, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("step sequence length = %d, want %d\n got: %v\nwant: %v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("step[%d] = %q, want %q\n full: %v", i, got[i], want[i], got)
		}
	}
}

// TestBindTransferLifecycle drives a two-member phone transfer in both
// directions plus unbind idempotency, proving the composed flow (send-code with
// no occupancy check -> bind clears the holder -> unbind -> bind back) matches
// the v11 semantics through the public API only.
func TestBindTransferLifecycle(t *testing.T) {
	st := binding.NewMemoryStore(
		binding.MemoryUser{ID: 1},
		binding.MemoryUser{ID: 2, Phone: heldPhone},
	)
	rec := &recorder{}
	codes := codeVerifier{rec: rec, valid: map[string]bool{
		"phone|" + heldPhone + "|CODE1": true,
		"phone|" + heldPhone + "|CODE2": true,
	}}
	sender := codeSender{rec: rec}
	svc := binding.New(st, pwdVerifier{rec: rec, accepted: synPassword}, nil, codes, sender, nil)
	ctx := context.Background()

	// Send-code for an already-held phone must still enqueue: v11 does no
	// occupancy check on sendCode.
	if err := svc.SendCode(binding.ChannelPhone, heldPhone); err != nil {
		t.Fatalf("SendCode(held phone) = %v, want nil", err)
	}
	mustEqualSteps(t, rec.snapshot(), "send:phone:"+heldPhone)

	// Bind by user 1 clears the current holder (2) and writes to 1, atomically.
	if err := svc.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelPhone, heldPhone, "CODE1", synPassword); err != nil {
		t.Fatalf("Bind(user1 <- user2) = %v, want nil", err)
	}
	snap := st.Snapshot()
	if snap[1].Phone != heldPhone || snap[2].Phone != "" {
		t.Fatalf("transfer wrong after bind: user1=%q user2=%q", snap[1].Phone, snap[2].Phone)
	}

	// Unbind clears user 1's phone.
	if err := svc.Unbind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelPhone, synPassword); err != nil {
		t.Fatalf("Unbind(user1) = %v, want nil", err)
	}
	if got := st.Snapshot()[1].Phone; got != "" {
		t.Fatalf("user1 phone after unbind = %q, want cleared", got)
	}

	// Bind by user 2 moves the phone back.
	if err := svc.Bind(ctx, binding.User{ID: 2, Password: "hash"}, binding.ChannelPhone, heldPhone, "CODE2", synPassword); err != nil {
		t.Fatalf("Bind(user2 <- user1) = %v, want nil", err)
	}
	snap = st.Snapshot()
	if snap[2].Phone != heldPhone || snap[1].Phone != "" {
		t.Fatalf("transfer wrong after bind-back: user2=%q user1=%q", snap[2].Phone, snap[1].Phone)
	}

	// Unbind is idempotent: clearing an already-empty column still succeeds.
	if err := svc.Unbind(ctx, binding.User{ID: 2, Password: "hash"}, binding.ChannelPhone, synPassword); err != nil {
		t.Fatalf("Unbind(user2) = %v, want nil", err)
	}
	if err := svc.Unbind(ctx, binding.User{ID: 2, Password: "hash"}, binding.ChannelPhone, synPassword); err != nil {
		t.Fatalf("Unbind(user2, already empty) = %v, want nil", err)
	}
}

// TestBindRollbackOnStoreFailure proves the composed Bind rolls back both
// parties when the persistence write fails after the password and code have
// already verified — the v11 transfer is a clear-then-write in one transaction,
// so a second-write failure must leave the holder untouched.
func TestBindRollbackOnStoreFailure(t *testing.T) {
	st := binding.NewMemoryStore(
		binding.MemoryUser{ID: 1, Email: "old@example.com"},
		binding.MemoryUser{ID: 2, Email: heldEmail},
	)
	rec := &recorder{}
	codes := codeVerifier{rec: rec, valid: map[string]bool{"email|" + heldEmail + "|CODE": true}}
	svc := binding.New(st, pwdVerifier{rec: rec, accepted: synPassword}, rateLimiter{rec: rec}, codes, nil, nil)
	ctx := context.Background()

	injected := errors.New("synthetic db write failure")
	st.FailSet(injected)

	err := svc.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelEmail, heldEmail, "CODE", synPassword)
	if err == nil {
		t.Fatalf("Bind with failing SetContact = nil, want error")
	}
	// The code was verified (we got past password + code), so the failure is at
	// the persistence write — the exact rollback point the v11 contract covers.
	mustEqualSteps(t, rec.snapshot(),
		"limit:user_bind_pwd_check:1",
		"pwd:"+synPassword,
		"code:email:"+heldEmail+":CODE",
	)

	// Rollback: holder (2) keeps the value, user 1 keeps its old value.
	snap := st.Snapshot()
	if snap[2].Email != heldEmail {
		t.Fatalf("holder email = %q, want %q (rollback)", snap[2].Email, heldEmail)
	}
	if snap[1].Email != "old@example.com" {
		t.Fatalf("actor email = %q, want %q (rollback)", snap[1].Email, "old@example.com")
	}

	// Clearing the fault and retrying succeeds: the transfer is not poisoned.
	st.FailSet(nil)
	if err := svc.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelEmail, heldEmail, "CODE", synPassword); err != nil {
		t.Fatalf("Bind after clearing fault = %v, want nil", err)
	}
	snap = st.Snapshot()
	if snap[1].Email != heldEmail || snap[2].Email != "" {
		t.Fatalf("transfer wrong after retry: user1=%q user2=%q", snap[1].Email, snap[2].Email)
	}
}

// TestV11OrderPreserved records the full cross-port invocation sequence and
// asserts the v11 verification order survives composition:
//
//   - bind: limiter -> current password -> (channel/format/host) -> code;
//   - unbind: channel -> limiter -> current password (no code);
//   - a wrong password stops before the code verifier;
//   - an exhausted rate-limit window stops before the password verifier.
func TestV11OrderPreserved(t *testing.T) {
	ctx := context.Background()

	newParts := func(limErr error) (*recorder, *binding.MemoryStore, *binding.Service) {
		rec := &recorder{}
		st := binding.NewMemoryStore(
			binding.MemoryUser{ID: 1},
			binding.MemoryUser{ID: 2, Phone: heldPhone},
		)
		codes := codeVerifier{rec: rec, valid: map[string]bool{"phone|" + heldPhone + "|CODE": true}}
		svc := binding.New(st, pwdVerifier{rec: rec, accepted: synPassword}, rateLimiter{rec: rec, err: limErr}, codes, nil, nil)
		return rec, st, svc
	}

	t.Run("successful bind order", func(t *testing.T) {
		rec, _, svc := newParts(nil)
		if err := svc.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelPhone, heldPhone, "CODE", synPassword); err != nil {
			t.Fatalf("Bind = %v, want nil", err)
		}
		mustEqualSteps(t, rec.snapshot(),
			"limit:user_bind_pwd_check:1",
			"pwd:"+synPassword,
			"code:phone:"+heldPhone+":CODE",
		)
	})

	t.Run("unbind order", func(t *testing.T) {
		rec, _, svc := newParts(nil)
		if err := svc.Unbind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelPhone, synPassword); err != nil {
			t.Fatalf("Unbind = %v, want nil", err)
		}
		mustEqualSteps(t, rec.snapshot(),
			"limit:user_bind_pwd_check:1",
			"pwd:"+synPassword,
		)
	})

	t.Run("wrong password stops before code", func(t *testing.T) {
		rec, _, svc := newParts(nil)
		err := svc.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelPhone, heldPhone, "CODE", "wrong-pw")
		if !errors.Is(err, binding.ErrOldPasswordIncorrect) {
			t.Fatalf("Bind(wrong password) = %v, want ErrOldPasswordIncorrect", err)
		}
		if binding.Code(err) != binding.CodeOldPasswordIncorrect {
			t.Fatalf("Code(err) = %q, want %q", binding.Code(err), binding.CodeOldPasswordIncorrect)
		}
		mustEqualSteps(t, rec.snapshot(),
			"limit:user_bind_pwd_check:1",
			"pwd:wrong-pw",
		)
	})

	t.Run("rate limit stops before password", func(t *testing.T) {
		rec, _, svc := newParts(errors.New("window exhausted"))
		err := svc.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelPhone, heldPhone, "CODE", synPassword)
		if !errors.Is(err, binding.ErrTooManyRequests) {
			t.Fatalf("Bind(rate limited) = %v, want ErrTooManyRequests", err)
		}
		mustEqualSteps(t, rec.snapshot(),
			"limit:user_bind_pwd_check:1",
		)
	})

	t.Run("unbind invalid channel stops before limiter and password", func(t *testing.T) {
		rec, st, svc := newParts(nil)
		err := svc.Unbind(ctx, binding.User{ID: 1, Password: "hash"}, "wechat", synPassword)
		if !errors.Is(err, binding.ErrValidationFailed) {
			t.Fatalf("Unbind(invalid channel) = %v, want ErrValidationFailed", err)
		}
		if binding.Code(err) != binding.CodeValidationFailed {
			t.Fatalf("Code(err) = %q, want %q", binding.Code(err), binding.CodeValidationFailed)
		}
		mustEqualSteps(t, rec.snapshot())
		snap := st.Snapshot()
		if snap[1].Phone != "" || snap[2].Phone != heldPhone {
			t.Fatalf("state changed on invalid channel: user1=%q user2=%q", snap[1].Phone, snap[2].Phone)
		}
	})
}

// TestEmailHostPolicyComposed confirms the host white/black policy is applied
// through the public Bind/SendCode entry points and gates the code before any
// transfer, using a synthetic config source (EmailHosts).
func TestEmailHostPolicyComposed(t *testing.T) {
	st := binding.NewMemoryStore(
		binding.MemoryUser{ID: 1},
		binding.MemoryUser{ID: 2, Email: "a@qq.com"},
	)
	rec := &recorder{}
	codes := codeVerifier{rec: rec, valid: map[string]bool{"email|a@qq.com|CODE": true}}
	sender := codeSender{rec: rec}
	white, black := []string{"allowed.com"}, []string(nil)
	hosts := func() ([]string, []string) { return white, black }
	svc := binding.New(st, pwdVerifier{rec: rec, accepted: synPassword}, nil, codes, sender, hosts)
	ctx := context.Background()

	// White-list miss blocks SendCode before the sender is touched.
	if err := svc.SendCode(binding.ChannelEmail, "a@qq.com"); !errors.Is(err, binding.ErrEmailHostNotAllowed) {
		t.Fatalf("SendCode(white miss) = %v, want ErrEmailHostNotAllowed", err)
	}
	if got := rec.snapshot(); len(got) != 0 {
		t.Fatalf("ports invoked on white-list miss: %v, want none", got)
	}

	// Black-list hit is independent of the white list: with qq.com present on
	// both lists, Bind passes the current password and then stops at the host
	// policy before the code verifier — the code is not consumed and nothing is
	// transferred.
	white, black = []string{"qq.com"}, []string{"qq.com"}
	if err := svc.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelEmail, "a@qq.com", "CODE", synPassword); !errors.Is(err, binding.ErrEmailHostNotAllowed) {
		t.Fatalf("Bind(blocked host) = %v, want ErrEmailHostNotAllowed", err)
	}
	mustEqualSteps(t, rec.snapshot(), "pwd:"+synPassword)
	if snap := st.Snapshot(); snap[2].Email != "a@qq.com" || snap[1].Email != "" {
		t.Fatalf("state changed on blocked host: user2=%q user1=%q", snap[2].Email, snap[1].Email)
	}

	// Case-sensitive host matching also passes through the composed Bind path:
	// a query for QQ.com is a white-list miss (not a match for qq.com).
	white, black = []string{"qq.com"}, nil
	rec2 := &recorder{}
	codes2 := codeVerifier{rec: rec2, valid: map[string]bool{"email|A@QQ.com|CODE": true}}
	svc2 := binding.New(st, pwdVerifier{rec: rec2, accepted: synPassword}, nil, codes2, sender, hosts)
	if err := svc2.Bind(ctx, binding.User{ID: 1, Password: "hash"}, binding.ChannelEmail, "A@QQ.com", "CODE", synPassword); !errors.Is(err, binding.ErrEmailHostNotAllowed) {
		t.Fatalf("Bind(case-mismatched host) = %v, want ErrEmailHostNotAllowed", err)
	}
	mustEqualSteps(t, rec2.snapshot(), "pwd:"+synPassword)
}
