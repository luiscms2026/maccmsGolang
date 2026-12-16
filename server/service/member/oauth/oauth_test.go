package oauth

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// --- test doubles (synthetic stubs only; no DB / cache / network) ---

// fakeStateStore is an in-memory StateStore with one-time consume semantics.
type fakeStateStore struct {
	mu      sync.Mutex
	seq     int
	states  map[string]string // state -> provider
	created []string
}

func newFakeStateStore() *fakeStateStore {
	return &fakeStateStore{states: make(map[string]string)}
}

func (f *fakeStateStore) Create(_ context.Context, provider string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	state := fmt.Sprintf("state-%d", f.seq)
	f.states[state] = provider
	f.created = append(f.created, state)
	return state, nil
}

func (f *fakeStateStore) Consume(_ context.Context, state string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	provider, ok := f.states[state]
	if !ok {
		return "", false, nil
	}
	delete(f.states, state)
	return provider, true, nil
}

// stubDriver is a synthetic OpenID driver (the "OpenID 替身").
type stubDriver struct {
	authorizeURL string
	profile      Profile
	err          error
}

func (d stubDriver) BuildAuthorizeURL(state, redirectURI string) string {
	return d.authorizeURL + "?state=" + state + "&redirect_uri=" + redirectURI
}

func (d stubDriver) FetchProfile(_ context.Context, code, redirectURI string) (Profile, error) {
	return d.profile, d.err
}

func driverFactory(drivers map[string]Driver) DriverFactory {
	return func(provider string) (Driver, error) {
		d, ok := drivers[provider]
		if !ok {
			return nil, ErrProviderUnsupported
		}
		return d, nil
	}
}

// stubTokenIssuer records issued member ids and returns a fixed token.
type stubTokenIssuer struct {
	mu        sync.Mutex
	uids      []uint32
	token     string
	expiresIn int
}

func (s *stubTokenIssuer) IssueOAuthLoginToken(_ context.Context, uid uint32, _ string) (string, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uids = append(s.uids, uid)
	return s.token, s.expiresIn, nil
}

func (s *stubTokenIssuer) UIDs() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uint32(nil), s.uids...)
}

// stubInviteCode records assignCode calls.
type stubInviteCode struct {
	mu   sync.Mutex
	uids []uint32
}

func (s *stubInviteCode) AssignCode(_ context.Context, uid uint32) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.uids = append(s.uids, uid)
	return nil
}

func (s *stubInviteCode) UIDs() []uint32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uint32(nil), s.uids...)
}

func boolPtr(b bool) *bool { return &b }

var fullConfig = Config{
	GithubClientID:     "gh-id",
	GithubClientSecret: "gh-secret",
	GiteeClientID:      "gt-id",
	GiteeClientSecret:  "gt-secret",
	QQClientID:         "qq-id",
	QQClientSecret:     "qq-secret",
	QQStatus:           true,
	WeixinClientID:     "wx-id",
	WeixinClientSecret: "wx-secret",
	WeixinStatus:       true,
}

// testDeps returns a fully wired Deps with github/gitee drivers and all four
// providers configured. Tests override individual fields as needed.
func testDeps() Deps {
	return Deps{
		StateStore:  newFakeStateStore(),
		RedirectURI: func(p string) string { return "https://example.test/cb/" + p },
		Tokens:      &stubTokenIssuer{token: "test-token", expiresIn: 7200},
		InviteCode:  &stubInviteCode{},
		OAuthConfig: func() Config { return fullConfig },
		UserConfig:  func() UserConfig { return UserConfig{} }, // both keys absent → enabled
		Drivers: driverFactory(map[string]Driver{
			ProviderGithub: stubDriver{authorizeURL: "https://github.com/login/oauth/authorize"},
			ProviderGitee:  stubDriver{authorizeURL: "https://gitee.com/oauth/authorize"},
		}),
	}
}

func githubDriverWith(profile Profile) DriverFactory {
	return driverFactory(map[string]Driver{
		ProviderGithub: stubDriver{authorizeURL: "https://github.com/login/oauth/authorize", profile: profile},
	})
}

func mustCreateState(t *testing.T, ss StateStore, provider string) string {
	t.Helper()
	state, err := ss.Create(context.Background(), provider)
	if err != nil {
		t.Fatalf("create state: %v", err)
	}
	return state
}

func userCount(store *MemoryStore) int { return len(store.SnapshotUsers()) }
func bindingCount(store *MemoryStore) int {
	return len(store.SnapshotBindings())
}

// --- AvailableProviders ---

func TestAvailableProviders(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want []string
	}{
		{"empty", Config{}, nil},
		{"github id only, no secret", Config{GithubClientID: "a"}, nil},
		{"github secret only, no id", Config{GithubClientSecret: "b"}, nil},
		{"github both", Config{GithubClientID: "a", GithubClientSecret: "b"}, []string{ProviderGithub}},
		{"gitee both", Config{GiteeClientID: "a", GiteeClientSecret: "b"}, []string{ProviderGitee}},
		{"qq both but status false", Config{QQClientID: "a", QQClientSecret: "b", QQStatus: false}, nil},
		{"qq both status true", Config{QQClientID: "a", QQClientSecret: "b", QQStatus: true}, []string{ProviderQQ}},
		{"weixin both status false", Config{WeixinClientID: "a", WeixinClientSecret: "b"}, nil},
		{"weixin both status true", Config{WeixinClientID: "a", WeixinClientSecret: "b", WeixinStatus: true}, []string{ProviderWeixin}},
		{"all four", fullConfig, []string{ProviderGithub, ProviderGitee, ProviderQQ, ProviderWeixin}},
		{"order github then qq", Config{GithubClientID: "g", GithubClientSecret: "g", QQClientID: "q", QQClientSecret: "q", QQStatus: true}, []string{ProviderGithub, ProviderQQ}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			svc := New(NewMemoryStore(), Deps{OAuthConfig: func() Config { return c.cfg }})
			got := svc.AvailableProviders()
			if len(got) != len(c.want) {
				t.Fatalf("AvailableProviders() = %v, want %v", got, c.want)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Fatalf("AvailableProviders() = %v, want %v", got, c.want)
				}
			}
		})
	}
}

// --- Authorize ---

func TestAuthorizeSuccess(t *testing.T) {
	store := NewMemoryStore()
	deps := testDeps()
	svc := New(store, deps)

	out, err := svc.Authorize(context.Background(), ProviderGithub)
	if err != nil {
		t.Fatalf("Authorize = %v, want nil", err)
	}
	if out.State == "" {
		t.Fatal("state is empty")
	}
	if !strings.Contains(out.AuthorizeURL, "state="+out.State) {
		t.Fatalf("authorize URL %q does not contain state=%s", out.AuthorizeURL, out.State)
	}
	if !strings.Contains(out.AuthorizeURL, "redirect_uri=") {
		t.Fatalf("authorize URL %q does not contain redirect_uri", out.AuthorizeURL)
	}
}

func TestAuthorizeDistinctStates(t *testing.T) {
	svc := New(NewMemoryStore(), testDeps())
	first, _ := svc.Authorize(context.Background(), ProviderGithub)
	second, _ := svc.Authorize(context.Background(), ProviderGithub)
	if first.State == second.State {
		t.Fatal("two authorizations returned the same state")
	}
}

func TestAuthorizeUnimplementedProvider(t *testing.T) {
	svc := New(NewMemoryStore(), testDeps())
	for _, p := range []string{"weibo", "facebook", ""} {
		if _, err := svc.Authorize(context.Background(), p); !errors.Is(err, ErrProviderUnsupported) {
			t.Errorf("Authorize(%q) = %v, want ErrProviderUnsupported", p, err)
		}
	}
}

// --- Callback: state validation ---

func TestCallbackForgedState(t *testing.T) {
	svc := New(NewMemoryStore(), testDeps())
	_, err := svc.Callback(context.Background(), ProviderGithub, "code", "forged-state", "127.0.0.1")
	if !errors.Is(err, ErrStateInvalid) || Code(err) != CodeStateInvalid {
		t.Fatalf("err = %v (code %q), want ErrStateInvalid", err, Code(err))
	}
}

func TestCallbackExpiredState(t *testing.T) {
	deps := testDeps()
	svc := New(NewMemoryStore(), deps)
	// Create then delete the state to simulate expiry/absence.
	state := mustCreateState(t, deps.StateStore, ProviderGithub)
	if _, ok, _ := deps.StateStore.Consume(context.Background(), state); !ok {
		t.Fatal("precondition: state should have been consumable once")
	}
	_, err := svc.Callback(context.Background(), ProviderGithub, "code", state, "127.0.0.1")
	if !errors.Is(err, ErrStateInvalid) {
		t.Fatalf("err = %v, want ErrStateInvalid", err)
	}
}

func TestCallbackReplayedState(t *testing.T) {
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "r-1", Email: "r1@example.test"})
	svc := New(NewMemoryStore(), deps)
	state := mustCreateState(t, deps.StateStore, ProviderGithub)

	first, err := svc.Callback(context.Background(), ProviderGithub, "code", state, "127.0.0.1")
	if err != nil || first.Status != StatusLogin {
		t.Fatalf("first callback = (%+v, %v), want login", first, err)
	}
	_, err = svc.Callback(context.Background(), ProviderGithub, "code", state, "127.0.0.1")
	if !errors.Is(err, ErrStateInvalid) {
		t.Fatalf("second callback err = %v, want ErrStateInvalid (one-time consume)", err)
	}
}

func TestCallbackStateProviderMismatch(t *testing.T) {
	deps := testDeps()
	svc := New(NewMemoryStore(), deps)
	state := mustCreateState(t, deps.StateStore, ProviderGitee)
	_, err := svc.Callback(context.Background(), ProviderGithub, "code", state, "127.0.0.1")
	if !errors.Is(err, ErrStateInvalid) {
		t.Fatalf("err = %v, want ErrStateInvalid", err)
	}
}

func TestCallbackUnimplementedProvider(t *testing.T) {
	svc := New(NewMemoryStore(), testDeps())
	// Even a forged-but-plausible state must be rejected on provider first.
	_, err := svc.Callback(context.Background(), "weibo", "code", "whatever", "127.0.0.1")
	if !errors.Is(err, ErrProviderUnsupported) {
		t.Fatalf("err = %v, want ErrProviderUnsupported", err)
	}
}

// --- Callback: first login ---

var accountNameRe = regexp.MustCompile(`^github_[a-f0-9]{16}$`)

func TestCallbackFirstLogin(t *testing.T) {
	store := NewMemoryStore()
	deps := testDeps()
	invite := &stubInviteCode{}
	deps.InviteCode = invite
	deps.Drivers = githubDriverWith(Profile{OpenID: "910001", Email: "brand-new@example.test", Nickname: "控制字符<script>昵称"})
	svc := New(store, deps)

	out, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if err != nil {
		t.Fatalf("Callback = %v, want nil", err)
	}
	if out.Status != StatusLogin || !out.Created || out.Token == "" {
		t.Fatalf("out = %+v, want status=login created=true token non-empty", out)
	}

	users := store.SnapshotUsers()
	if len(users) != 1 {
		t.Fatalf("users = %d, want 1", len(users))
	}
	u := users[0]
	if !accountNameRe.MatchString(u.Name) {
		t.Fatalf("user.name = %q, want ^github_[a-f0-9]{16}$", u.Name)
	}
	if u.Password != "" {
		t.Fatalf("user.password = %q, want empty (pure OAuth account)", u.Password)
	}
	if u.Email != "brand-new@example.test" {
		t.Fatalf("user.email = %q, want carried over", u.Email)
	}
	if u.Status != StatusActive {
		t.Fatalf("user.status = %d, want active", u.Status)
	}
	// Nickname keeps CJK + angle brackets (not FormatCharGuard-disallowed).
	if u.NickName != "控制字符<script>昵称" {
		t.Fatalf("user.nick_name = %q", u.NickName)
	}

	bindings := store.SnapshotBindings()
	if len(bindings) != 1 || bindings[0].UID != u.ID || bindings[0].Provider != ProviderGithub || bindings[0].OpenID != "910001" {
		t.Fatalf("bindings = %+v, want one binding for uid %d openid 910001", bindings, u.ID)
	}
	if got := invite.UIDs(); len(got) != 1 || got[0] != u.ID {
		t.Fatalf("assignCode calls = %v, want exactly [%d]", got, u.ID)
	}
}

func TestCallbackFirstLoginNoEmail(t *testing.T) {
	store := NewMemoryStore()
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "940001", Email: "", Nickname: "No Email"})
	svc := New(store, deps)

	out, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if err != nil || !out.Created {
		t.Fatalf("Callback = (%+v, %v), want created", out, err)
	}
	users := store.SnapshotUsers()
	if len(users) != 1 || users[0].Email != "" {
		t.Fatalf("users = %+v, want one with empty email", users)
	}
}

func TestCallbackDirtyNicknameLeftEmpty(t *testing.T) {
	store := NewMemoryStore()
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "950001", Email: "", Nickname: "Evil\u202eName"})
	svc := New(store, deps)

	if _, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1"); err != nil {
		t.Fatalf("Callback = %v, want nil (dirty nickname must not reject login)", err)
	}
	users := store.SnapshotUsers()
	if len(users) != 1 || users[0].NickName != "" {
		t.Fatalf("nick_name = %q, want empty", users[0].NickName)
	}
}

func TestCallbackLongNicknameTruncated(t *testing.T) {
	store := NewMemoryStore()
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "950002", Email: "", Nickname: strings.Repeat("长", 50)})
	svc := New(store, deps)

	if _, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1"); err != nil {
		t.Fatalf("Callback = %v, want nil", err)
	}
	users := store.SnapshotUsers()
	if len(users) != 1 {
		t.Fatalf("users = %d, want 1", len(users))
	}
	if got := len([]rune(users[0].NickName)); got != NicknameMaxLength {
		t.Fatalf("nick_name rune count = %d, want %d", got, NicknameMaxLength)
	}
}

// --- Callback: already bound ---

func TestCallbackAlreadyBound(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 7, Name: "existing", Password: "hash", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 1, UID: 7, Provider: ProviderGithub, OpenID: "920001"})
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "920001", Email: "whatever@example.test"})
	svc := New(store, deps)

	before := userCount(store)
	out, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if err != nil {
		t.Fatalf("Callback = %v, want nil", err)
	}
	if out.Created || out.Status != StatusLogin || out.Token == "" {
		t.Fatalf("out = %+v, want created=false login token non-empty", out)
	}
	if userCount(store) != before || bindingCount(store) != 1 {
		t.Fatalf("users=%d bindings=%d, want unchanged (%d, 1)", userCount(store), bindingCount(store), before)
	}
	if got := deps.Tokens.(*stubTokenIssuer).UIDs(); len(got) != 1 || got[0] != 7 {
		t.Fatalf("issued uids = %v, want [7]", got)
	}
}

func TestCallbackBoundUserMissing(t *testing.T) {
	store := NewMemoryStore()
	store.SeedBinding(MemoryBinding{ID: 1, UID: 99, Provider: ProviderGithub, OpenID: "orphan"})
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "orphan", Email: ""})
	svc := New(store, deps)

	_, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if !errors.Is(err, ErrBindingTargetMissing) {
		t.Fatalf("err = %v, want ErrBindingTargetMissing", err)
	}
}

// --- Callback: email conflict (v11 取舍 7) ---

func TestCallbackEmailConflict(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 5, Name: "victim", Password: "OriginalSecret!", Email: "victim@example.test", Status: StatusActive})
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "930001", Email: "victim@example.test"})
	svc := New(store, deps)

	_, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if !errors.Is(err, ErrBindRequired) || Code(err) != CodeBindRequired {
		t.Fatalf("err = %v (code %q), want ErrBindRequired (409)", err, Code(err))
	}
	// No binding, no new account, no token issued.
	if bindingCount(store) != 0 {
		t.Fatalf("bindings = %d, want 0", bindingCount(store))
	}
	if userCount(store) != 1 {
		t.Fatalf("users = %d, want 1 (no new account)", userCount(store))
	}
	if got := deps.Tokens.(*stubTokenIssuer).UIDs(); len(got) != 0 {
		t.Fatalf("issued uids = %v, want none", got)
	}
}

// --- Callback: registration gate (issue #813) ---

func TestCallbackRegistrationDisabled(t *testing.T) {
	for _, key := range []string{"status", "reg_open"} {
		t.Run(key, func(t *testing.T) {
			store := NewMemoryStore()
			deps := testDeps()
			deps.Drivers = githubDriverWith(Profile{OpenID: "i813-" + key, Email: "i813@example.test"})
			uc := UserConfig{}
			if key == "status" {
				uc.Status = boolPtr(false)
			} else {
				uc.RegOpen = boolPtr(false)
			}
			deps.UserConfig = func() UserConfig { return uc }
			svc := New(store, deps)

			_, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
			if !errors.Is(err, ErrRegistrationDisabled) {
				t.Fatalf("err = %v, want ErrRegistrationDisabled", err)
			}
			if userCount(store) != 0 || bindingCount(store) != 0 {
				t.Fatalf("users=%d bindings=%d, want 0/0", userCount(store), bindingCount(store))
			}
		})
	}
}

func TestCallbackAlreadyBoundIgnoresRegistrationDisabled(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 3, Name: "bound", Password: "", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 1, UID: 3, Provider: ProviderGithub, OpenID: "981303"})
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "981303", Email: "bound@example.test"})
	deps.UserConfig = func() UserConfig { return UserConfig{Status: boolPtr(false)} }
	svc := New(store, deps)

	out, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if err != nil || out.Created || out.Status != StatusLogin {
		t.Fatalf("Callback = (%+v, %v), want login created=false (issue #813)", out, err)
	}
}

// --- Callback: exchange failure ---

func TestCallbackExchangeFailed(t *testing.T) {
	deps := testDeps()
	deps.Drivers = driverFactory(map[string]Driver{
		ProviderGithub: stubDriver{err: errors.New("network")},
	})
	svc := New(NewMemoryStore(), deps)

	_, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if !errors.Is(err, ErrExchangeFailed) {
		t.Fatalf("err = %v, want ErrExchangeFailed", err)
	}
}

// --- Callback: concurrent first-login (uk_provider_openid fallback) ---

func TestCallbackConcurrentFirstLogin(t *testing.T) {
	store := NewMemoryStore()
	deps := testDeps()
	invite := &stubInviteCode{}
	deps.InviteCode = invite
	deps.Drivers = githubDriverWith(Profile{OpenID: "c-1", Email: "c1@example.test"})
	svc := New(store, deps)

	const n = 2
	results := make([]struct {
		out CallbackOut
		err error
	}, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			state, serr := deps.StateStore.Create(context.Background(), ProviderGithub)
			if serr != nil {
				results[i].err = serr
				return
			}
			results[i].out, results[i].err = svc.Callback(context.Background(), ProviderGithub, "code", state, "127.0.0.1")
		}(i)
	}
	close(start)
	wg.Wait()

	created := 0
	joined := 0
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("call %d: err = %v", i, r.err)
		}
		if r.out.Status != StatusLogin || r.out.Token == "" {
			t.Fatalf("call %d: out = %+v, want login with token", i, r.out)
		}
		if r.out.Created {
			created++
		} else {
			joined++
		}
	}
	if created != 1 || joined != 1 {
		t.Fatalf("created=%d joined=%d, want exactly 1/1", created, joined)
	}
	if userCount(store) != 1 || bindingCount(store) != 1 {
		t.Fatalf("users=%d bindings=%d, want exactly 1/1 (no orphan account)", userCount(store), bindingCount(store))
	}
	// Both requests logged into the same account.
	uids := deps.Tokens.(*stubTokenIssuer).UIDs()
	if len(uids) != 2 || uids[0] != uids[1] {
		t.Fatalf("issued uids = %v, want two calls with the same uid", uids)
	}
	bindings := store.SnapshotBindings()
	if bindings[0].UID != uids[0] {
		t.Fatalf("binding uid = %d, want %d", bindings[0].UID, uids[0])
	}
	// Only the winner assigns the invite code.
	if got := invite.UIDs(); len(got) != 1 || got[0] != uids[0] {
		t.Fatalf("assignCode calls = %v, want exactly [%d]", got, uids[0])
	}
}

// TestCreateAccountJoiningRaceBackstop drives the transaction-level
// uk_provider_openid backstop deterministically: both goroutines call
// createAccountJoiningRace directly (as if both had already seen "no binding"
// in the callback's pre-check and raced past it). The unique index is then the
// only thing deciding the winner — the loser's transaction must roll back and
// re-read the winner's uid. This is the scenario the end-to-end callback test
// cannot guarantee (its loser may take the already-bound path instead).
func TestCreateAccountJoiningRaceBackstop(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store, testDeps())

	const n = 2
	type result struct {
		uid     uint32
		created bool
		err     error
	}
	results := make([]result, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			uid, created, err := svc.createAccountJoiningRace(context.Background(), ProviderGithub, Profile{OpenID: "bk-1", Email: "bk@example.test"})
			results[i] = result{uid: uid, created: created, err: err}
		}(i)
	}
	close(start)
	wg.Wait()

	created, joined := 0, 0
	var winner uint32
	for i, r := range results {
		if r.err != nil {
			t.Fatalf("call %d: err = %v", i, r.err)
		}
		if r.uid == 0 {
			t.Fatalf("call %d: uid = 0", i)
		}
		if r.created {
			created++
			winner = r.uid
		} else {
			joined++
			if winner == 0 {
				winner = r.uid
			}
		}
	}
	if created != 1 || joined != 1 {
		t.Fatalf("created=%d joined=%d, want exactly 1/1", created, joined)
	}
	for _, r := range results {
		if r.uid != winner {
			t.Fatalf("uid %d != winner %d (loser must join the winner's account)", r.uid, winner)
		}
	}
	if userCount(store) != 1 || bindingCount(store) != 1 {
		t.Fatalf("users=%d bindings=%d, want 1/1 (no orphan account)", userCount(store), bindingCount(store))
	}
}

// --- Callback: transaction rollback on insert-binding failure ---

func TestCallbackRollbackOnInsertBindingFailure(t *testing.T) {
	store := NewMemoryStore()
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "rb-1", Email: "rb@example.test"})
	svc := New(store, deps)
	boom := errors.New("boom")
	store.FailInsertBinding(boom)

	_, err := svc.Callback(context.Background(), ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub), "127.0.0.1")
	if err == nil || !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if userCount(store) != 0 || bindingCount(store) != 0 {
		t.Fatalf("users=%d bindings=%d, want 0/0 (user insert rolled back)", userCount(store), bindingCount(store))
	}
}

// --- Bind ---

func TestBindSuccess(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 11, Name: "alice", Status: StatusActive})
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "700001", Email: ""})
	svc := New(store, deps)

	out, err := svc.Bind(context.Background(), User{ID: 11}, ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub))
	if err != nil {
		t.Fatalf("Bind = %v, want nil", err)
	}
	if out.ID == 0 || out.Provider != ProviderGithub {
		t.Fatalf("out = %+v, want id>0 provider github", out)
	}
	bindings := store.SnapshotBindings()
	if len(bindings) != 1 || bindings[0].UID != 11 || bindings[0].OpenID != "700001" {
		t.Fatalf("bindings = %+v, want one for uid 11 openid 700001", bindings)
	}
}

func TestBindIdempotentSameUser(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 12, Name: "bob", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 5, UID: 12, Provider: ProviderGithub, OpenID: "720001"})
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "720001", Email: ""})
	svc := New(store, deps)

	out, err := svc.Bind(context.Background(), User{ID: 12}, ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub))
	if err != nil {
		t.Fatalf("Bind = %v, want nil", err)
	}
	if out.ID != 5 {
		t.Fatalf("out.ID = %d, want 5 (existing row)", out.ID)
	}
	if bindingCount(store) != 1 {
		t.Fatalf("bindings = %d, want 1 (no re-insert)", bindingCount(store))
	}
}

func TestBindDuplicateOtherUser(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 13, Name: "owner", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 6, UID: 13, Provider: ProviderGithub, OpenID: "710001"})
	store.SeedUser(MemoryUser{ID: 14, Name: "other", Status: StatusActive})
	deps := testDeps()
	deps.Drivers = githubDriverWith(Profile{OpenID: "710001", Email: ""})
	svc := New(store, deps)

	_, err := svc.Bind(context.Background(), User{ID: 14}, ProviderGithub, "code", mustCreateState(t, deps.StateStore, ProviderGithub))
	if !errors.Is(err, ErrBindingDuplicate) || Code(err) != CodeBindingDuplicate {
		t.Fatalf("err = %v (code %q), want ErrBindingDuplicate (409)", err, Code(err))
	}
	if bindingCount(store) != 1 {
		t.Fatalf("bindings = %d, want 1 (unchanged)", bindingCount(store))
	}
}

func TestBindInvalidState(t *testing.T) {
	deps := testDeps()
	svc := New(NewMemoryStore(), deps)
	_, err := svc.Bind(context.Background(), User{ID: 1}, ProviderGithub, "code", "bad-state")
	if !errors.Is(err, ErrStateInvalid) {
		t.Fatalf("err = %v, want ErrStateInvalid", err)
	}
}

func TestBindUnimplementedProvider(t *testing.T) {
	svc := New(NewMemoryStore(), testDeps())
	_, err := svc.Bind(context.Background(), User{ID: 1}, "weibo", "code", "state")
	if !errors.Is(err, ErrProviderUnsupported) {
		t.Fatalf("err = %v, want ErrProviderUnsupported", err)
	}
}

// --- List ---

func TestListOwnBindingsOnly(t *testing.T) {
	store := NewMemoryStore()
	store.SeedBinding(MemoryBinding{ID: 1, UID: 21, Provider: ProviderGithub, OpenID: "a"})
	store.SeedBinding(MemoryBinding{ID: 2, UID: 22, Provider: ProviderGithub, OpenID: "b"})
	store.SeedBinding(MemoryBinding{ID: 3, UID: 21, Provider: ProviderGitee, OpenID: "c"})
	svc := New(store, testDeps())

	out, err := svc.List(context.Background(), User{ID: 21})
	if err != nil {
		t.Fatalf("List = %v, want nil", err)
	}
	if len(out) != 2 || out[0].ID != 1 || out[1].ID != 3 {
		t.Fatalf("out = %+v, want ids [1 3] in order", out)
	}
}

// --- Unbind ---

func TestUnbindWithRemaining(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 31, Name: "u", Password: "", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 1, UID: 31, Provider: ProviderGithub, OpenID: "a"})
	store.SeedBinding(MemoryBinding{ID: 2, UID: 31, Provider: ProviderGitee, OpenID: "b"})
	svc := New(store, testDeps())

	if err := svc.Unbind(context.Background(), User{ID: 31}, 1); err != nil {
		t.Fatalf("Unbind = %v, want nil", err)
	}
	left := store.SnapshotBindings()
	if len(left) != 1 || left[0].ID != 2 {
		t.Fatalf("bindings = %+v, want only id 2", left)
	}
}

func TestUnbindLastBindingNoPassword(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 32, Name: "u", Password: "", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 1, UID: 32, Provider: ProviderGithub, OpenID: "a"})
	svc := New(store, testDeps())

	err := svc.Unbind(context.Background(), User{ID: 32}, 1)
	if !errors.Is(err, ErrLastBindingProtected) || Code(err) != CodeLastBindingProtected {
		t.Fatalf("err = %v (code %q), want ErrLastBindingProtected (422)", err, Code(err))
	}
	if bindingCount(store) != 1 {
		t.Fatalf("bindings = %d, want 1 (not deleted)", bindingCount(store))
	}
}

func TestUnbindLastBindingWithPassword(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 33, Name: "u", Password: "hash", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 1, UID: 33, Provider: ProviderGithub, OpenID: "a"})
	svc := New(store, testDeps())

	if err := svc.Unbind(context.Background(), User{ID: 33}, 1); err != nil {
		t.Fatalf("Unbind = %v, want nil (password provides a fallback login)", err)
	}
	if bindingCount(store) != 0 {
		t.Fatalf("bindings = %d, want 0", bindingCount(store))
	}
}

func TestUnbindNotOwned(t *testing.T) {
	store := NewMemoryStore()
	store.SeedBinding(MemoryBinding{ID: 1, UID: 41, Provider: ProviderGithub, OpenID: "a"})
	svc := New(store, testDeps())

	err := svc.Unbind(context.Background(), User{ID: 42}, 1)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if bindingCount(store) != 1 {
		t.Fatalf("bindings = %d, want 1 (unchanged)", bindingCount(store))
	}
}

func TestUnbindConcurrentLastTwo(t *testing.T) {
	store := NewMemoryStore()
	store.SeedUser(MemoryUser{ID: 51, Name: "u", Password: "", Status: StatusActive})
	store.SeedBinding(MemoryBinding{ID: 1, UID: 51, Provider: ProviderGithub, OpenID: "a"})
	store.SeedBinding(MemoryBinding{ID: 2, UID: 51, Provider: ProviderGitee, OpenID: "b"})
	svc := New(store, testDeps())

	const n = 2
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = svc.Unbind(context.Background(), User{ID: 51}, uint64(i+1))
		}(i)
	}
	close(start)
	wg.Wait()

	ok, protected := 0, 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrLastBindingProtected):
			protected++
		default:
			t.Fatalf("unbind %d: unexpected err %v", i, err)
		}
	}
	if ok != 1 || protected != 1 {
		t.Fatalf("ok=%d protected=%d, want exactly 1/1", ok, protected)
	}
	left := store.SnapshotBindings()
	if len(left) != 1 {
		t.Fatalf("bindings = %+v, want exactly 1 remaining", left)
	}
	if left[0].ID != 1 && left[0].ID != 2 {
		t.Fatalf("remaining id = %d, want 1 or 2", left[0].ID)
	}
}

// --- sanitizeNickname ---

func TestSanitizeNickname(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"\t\n\r ", ""},
		{"Octo Cat", "Octo Cat"},
		{"控制字符<script>昵称", "控制字符<script>昵称"},
		{"Evil\u202eName", ""}, // U+202E (Cf) rejected whole nickname
		{strings.Repeat("长", 50), strings.Repeat("长", 30)},
		{"  padded  ", "padded"}, // PHP trim only trims the default charset, not internal spaces
	}
	for _, c := range cases {
		if got := sanitizeNickname(c.in); got != c.want {
			t.Errorf("sanitizeNickname(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
