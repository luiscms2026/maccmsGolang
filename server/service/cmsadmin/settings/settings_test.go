package settings

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// mailScope is a synthetic scope exercising every field shape: plain strings,
// int, bool, enum and two secret string fields. Values are synthetic only.
func mailScope() *Scope {
	return NewScope("mail",
		Field{Name: "host", Type: TypeString, MaxLen: 255, Default: ""},
		Field{Name: "from", Type: TypeString, MaxLen: 255, Default: ""},
		Field{Name: "port", Type: TypeInt, Default: int64(587)},
		Field{Name: "tls", Type: TypeBool, Default: true},
		Field{Name: "driver", Type: TypeEnum, Enum: []string{"smtp", "sendmail"}, Default: "smtp"},
		Field{Name: "password", Type: TypeString, Secret: true, Default: ""},
		Field{Name: "secret", Type: TypeString, Secret: true, Default: ""},
	)
}

func newSvc(t *testing.T) (*Service, *MemoryStore) {
	t.Helper()
	return New(NewDefinition(mailScope()), NewMemoryStore()), NewMemoryStore()
}

func seed(t *testing.T, svc *Service) {
	t.Helper()
	_, err := svc.Update(context.Background(), "mail", map[string]any{
		"host":     "smtp.example.test",
		"from":     "noreply@example.test",
		"port":     int64(465),
		"password": "real-password",
		"secret":   "real-secret",
	})
	if err != nil {
		t.Fatalf("seed update: %v", err)
	}
}

func TestGetUnknownScope(t *testing.T) {
	svc, _ := newSvc(t)
	_, err := svc.Get(context.Background(), "nope")
	if !errors.Is(err, ErrUnknownScope) {
		t.Fatalf("expected ErrUnknownScope, got %v", err)
	}
}

func TestGetAppliesDefaults(t *testing.T) {
	svc, _ := newSvc(t)
	got, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got["port"] != int64(587) {
		t.Fatalf("expected default port 587, got %#v", got["port"])
	}
	if got["tls"] != true {
		t.Fatalf("expected default tls true, got %#v", got["tls"])
	}
	if got["driver"] != "smtp" {
		t.Fatalf("expected default driver smtp, got %#v", got["driver"])
	}
}

func TestUpdateRejectsUnknownKeyWithoutSideEffect(t *testing.T) {
	svc, store := newSvc(t)
	seed(t, svc)

	before, _ := svc.Get(context.Background(), "mail")

	_, err := svc.Update(context.Background(), "mail", map[string]any{
		"host":      "new-host.example.test",
		"not_a_key": "value",
	})
	if !errors.Is(err, ErrUnknownKey) {
		t.Fatalf("expected ErrUnknownKey, got %v", err)
	}

	after, _ := svc.Get(context.Background(), "mail")
	if after["host"] != before["host"] {
		t.Fatalf("failed update must not write any key: host changed from %#v to %#v", before["host"], after["host"])
	}
	if _, err := store.Load(context.Background(), "mail"); err != nil {
		t.Fatalf("store.Load: %v", err)
	}
}

func TestUpdateUnknownScope(t *testing.T) {
	svc, _ := newSvc(t)
	_, err := svc.Update(context.Background(), "nope", map[string]any{"host": "x"})
	if !errors.Is(err, ErrUnknownScope) {
		t.Fatalf("expected ErrUnknownScope, got %v", err)
	}
}

func TestPartialUpdatePreservesOtherKeys(t *testing.T) {
	svc, _ := newSvc(t)
	seed(t, svc)

	got, err := svc.Update(context.Background(), "mail", map[string]any{"host": "smtp2.example.test"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got["host"] != "smtp2.example.test" {
		t.Fatalf("expected host updated, got %#v", got["host"])
	}

	real, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if real["from"] != "noreply@example.test" {
		t.Fatalf("partial update must preserve from, got %#v", real["from"])
	}
	if real["port"] != int64(465) {
		t.Fatalf("partial update must preserve port, got %#v", real["port"])
	}
	if real["password"] != "real-password" {
		t.Fatalf("partial update must preserve secret password, got %#v", real["password"])
	}
}

func TestGetForAdminMasksNonEmptySecrets(t *testing.T) {
	svc, _ := newSvc(t)
	seed(t, svc)

	got, err := svc.GetForAdmin(context.Background(), "mail")
	if err != nil {
		t.Fatalf("GetForAdmin: %v", err)
	}
	if got["password"] != SecretMask {
		t.Fatalf("expected password masked to %q, got %#v", SecretMask, got["password"])
	}
	if got["secret"] != SecretMask {
		t.Fatalf("expected secret masked to %q, got %#v", SecretMask, got["secret"])
	}
	if got["host"] != "smtp.example.test" {
		t.Fatalf("non-secret host must not be masked, got %#v", got["host"])
	}
}

func TestGetForAdminEmptySecretStaysEmpty(t *testing.T) {
	svc, _ := newSvc(t)
	// Only non-secret fields set; secrets remain empty.
	if _, err := svc.Update(context.Background(), "mail", map[string]any{"host": "h.example.test"}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	got, err := svc.GetForAdmin(context.Background(), "mail")
	if err != nil {
		t.Fatalf("GetForAdmin: %v", err)
	}
	if got["password"] != "" {
		t.Fatalf("empty secret must stay empty to distinguish unconfigured, got %#v", got["password"])
	}
}

func TestMaskWriteDoesNotOverwriteSecret(t *testing.T) {
	svc, _ := newSvc(t)
	seed(t, svc)

	got, err := svc.Update(context.Background(), "mail", map[string]any{"password": SecretMask})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got["password"] != SecretMask {
		t.Fatalf("admin view should still be masked, got %#v", got["password"])
	}

	real, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if real["password"] != "real-password" {
		t.Fatalf("mask write must not overwrite stored secret, got %#v", real["password"])
	}
}

func TestEmptyWriteDoesNotOverwriteSecret(t *testing.T) {
	svc, _ := newSvc(t)
	seed(t, svc)

	if _, err := svc.Update(context.Background(), "mail", map[string]any{"secret": ""}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	real, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if real["secret"] != "real-secret" {
		t.Fatalf("empty secret write must not clear stored value, got %#v", real["secret"])
	}
}

func TestMixedPatchSkipsMaskAndAppliesOthers(t *testing.T) {
	svc, _ := newSvc(t)
	seed(t, svc)

	if _, err := svc.Update(context.Background(), "mail", map[string]any{
		"host":     "smtp3.example.test",
		"password": SecretMask,
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}

	real, err := svc.Get(context.Background(), "mail")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if real["host"] != "smtp3.example.test" {
		t.Fatalf("expected host updated in mixed patch, got %#v", real["host"])
	}
	if real["password"] != "real-password" {
		t.Fatalf("mask in mixed patch must not overwrite secret, got %#v", real["password"])
	}
}

func TestTypeValidation(t *testing.T) {
	svc, _ := newSvc(t)

	if _, err := svc.Update(context.Background(), "mail", map[string]any{"host": 123}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("expected ErrTypeMismatch for non-string host, got %v", err)
	}
	if _, err := svc.Update(context.Background(), "mail", map[string]any{"port": "465"}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("expected ErrTypeMismatch for string port, got %v", err)
	}
	if _, err := svc.Update(context.Background(), "mail", map[string]any{"tls": "yes"}); !errors.Is(err, ErrTypeMismatch) {
		t.Fatalf("expected ErrTypeMismatch for string tls, got %v", err)
	}
}

func TestEnumValidation(t *testing.T) {
	svc, _ := newSvc(t)
	if _, err := svc.Update(context.Background(), "mail", map[string]any{"driver": "smtp"}); err != nil {
		t.Fatalf("valid enum must be accepted: %v", err)
	}
	if _, err := svc.Update(context.Background(), "mail", map[string]any{"driver": "nonsense"}); !errors.Is(err, ErrInvalidEnum) {
		t.Fatalf("expected ErrInvalidEnum, got %v", err)
	}
}

func TestStringMaxLength(t *testing.T) {
	svc, _ := newSvc(t)
	long := make([]byte, 256)
	for i := range long {
		long[i] = 'a'
	}
	if _, err := svc.Update(context.Background(), "mail", map[string]any{"host": string(long)}); !errors.Is(err, ErrTooLong) {
		t.Fatalf("expected ErrTooLong, got %v", err)
	}
}

func TestUpdateReturnsMaskedView(t *testing.T) {
	svc, _ := newSvc(t)
	got, err := svc.Update(context.Background(), "mail", map[string]any{"password": "fresh-secret"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got["password"] != SecretMask {
		t.Fatalf("update response must be masked, got %#v", got["password"])
	}
	real, _ := svc.Get(context.Background(), "mail")
	if real["password"] != "fresh-secret" {
		t.Fatalf("real value must be persisted, got %#v", real["password"])
	}
}

// boundsScope is a synthetic scope carrying a bounded int and a URL field so
// the atomicity regression can exercise ErrOutOfRange and ErrInvalidURL
// through a mixed (valid+invalid) patch, mirroring v11's whole-request
// rollback on any cross-field validation failure.
func boundsScope() *Scope {
	return NewScope("bounds",
		Field{Name: "label", Type: TypeString, MaxLen: 255, Default: ""},
		Field{Name: "n", Type: TypeInt, Min: numPtr(1), Max: numPtr(10), Default: int64(5)},
		Field{Name: "u", Type: TypeURL, MaxLen: 255, Default: ""},
	)
}

// TestUpdateFailureKeepsWholeScopeUnchanged is the regression for "partial
// update failure keeps the original value unchanged": every failure mode must
// reject the patch and leave the scope byte-identical, including the valid key
// bundled into the same patch. This is v11's transaction semantic — any
// cross-field validation failure rolls the whole write back.
func TestUpdateFailureKeepsWholeScopeUnchanged(t *testing.T) {
	cases := []struct {
		name    string
		scope   *Scope
		seed    map[string]any
		patch   map[string]any
		wantErr error
	}{
		{
			name:    "unknown_key",
			scope:   mailScope(),
			seed:    map[string]any{"host": "smtp.example.test", "from": "noreply@example.test", "port": int64(465)},
			patch:   map[string]any{"host": "new.example.test", "bogus": "x"},
			wantErr: ErrUnknownKey,
		},
		{
			name:    "type_mismatch",
			scope:   mailScope(),
			seed:    map[string]any{"host": "smtp.example.test", "from": "noreply@example.test"},
			patch:   map[string]any{"host": "new.example.test", "port": "not-an-int"},
			wantErr: ErrTypeMismatch,
		},
		{
			name:    "invalid_enum",
			scope:   mailScope(),
			seed:    map[string]any{"host": "smtp.example.test", "driver": "smtp"},
			patch:   map[string]any{"host": "new.example.test", "driver": "nonsense"},
			wantErr: ErrInvalidEnum,
		},
		{
			name:    "too_long",
			scope:   mailScope(),
			seed:    map[string]any{"host": "smtp.example.test"},
			patch:   map[string]any{"host": "new.example.test", "from": strings.Repeat("a", 256)},
			wantErr: ErrTooLong,
		},
		{
			name:    "out_of_range",
			scope:   boundsScope(),
			seed:    map[string]any{"label": "orig", "n": int64(5)},
			patch:   map[string]any{"label": "changed", "n": int64(11)},
			wantErr: ErrOutOfRange,
		},
		{
			name:    "invalid_url",
			scope:   boundsScope(),
			seed:    map[string]any{"label": "orig", "u": "https://ok.example.test/"},
			patch:   map[string]any{"label": "changed", "u": "javascript:alert(1)"},
			wantErr: ErrInvalidURL,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(NewDefinition(tc.scope), NewMemoryStore())
			if _, err := svc.Update(context.Background(), tc.scope.Name, tc.seed); err != nil {
				t.Fatalf("seed: %v", err)
			}
			before, err := svc.Get(context.Background(), tc.scope.Name)
			if err != nil {
				t.Fatalf("before Get: %v", err)
			}
			if _, err := svc.Update(context.Background(), tc.scope.Name, tc.patch); !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected %v, got %v", tc.wantErr, err)
			}
			after, err := svc.Get(context.Background(), tc.scope.Name)
			if err != nil {
				t.Fatalf("after Get: %v", err)
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("failed update must leave scope unchanged:\nbefore=%#v\nafter =%#v", before, after)
			}
		})
	}
}

// errSaveBoom is a synthetic persistence failure used to prove the service
// never mutates the store before a failed Save.
var errSaveBoom = errors.New("save boom")

// failSaveStore delegates Load to a wrapped Store and fails Save, while
// counting Save attempts.
type failSaveStore struct {
	Store
	saveCalls int
}

func (f *failSaveStore) Save(_ context.Context, _ string, _ map[string]any) error {
	f.saveCalls++
	return errSaveBoom
}

// TestUpdateSaveFailureKeepsOriginal proves that when the store rejects a Save
// the original values are left untouched (the service builds the merged map
// locally and never pre-mutates the store).
func TestUpdateSaveFailureKeepsOriginal(t *testing.T) {
	base := NewMemoryStore()
	seedSvc := New(NewDefinition(mailScope()), base)
	if _, err := seedSvc.Update(context.Background(), "mail", map[string]any{
		"host": "smtp.example.test",
		"from": "noreply@example.test",
		"port": int64(465),
	}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	before, _ := seedSvc.Get(context.Background(), "mail")

	failing := &failSaveStore{Store: base}
	failSvc := New(NewDefinition(mailScope()), failing)
	if _, err := failSvc.Update(context.Background(), "mail", map[string]any{"host": "new.example.test"}); !errors.Is(err, errSaveBoom) {
		t.Fatalf("expected save error, got %v", err)
	}
	if failing.saveCalls == 0 {
		t.Fatalf("expected Save to be attempted")
	}

	after, _ := seedSvc.Get(context.Background(), "mail")
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed save must leave original values:\nbefore=%#v\nafter =%#v", before, after)
	}
}

// failLoadStore fails Load with a synthetic error and counts Save attempts, so
// the test can prove a Load failure short-circuits before any write.
type failLoadStore struct {
	saveCalls int
}

func (f *failLoadStore) Load(_ context.Context, _ string) (map[string]any, error) {
	return nil, errSaveBoom
}

func (f *failLoadStore) Save(_ context.Context, _ string, _ map[string]any) error {
	f.saveCalls++
	return nil
}

// TestUpdateLoadFailureReturnsErrorWithoutSave proves a failed Load propagates
// and no Save is attempted, so a read failure can never partially write.
func TestUpdateLoadFailureReturnsErrorWithoutSave(t *testing.T) {
	failing := &failLoadStore{}
	svc := New(NewDefinition(mailScope()), failing)
	if _, err := svc.Update(context.Background(), "mail", map[string]any{"host": "x.example.test"}); !errors.Is(err, errSaveBoom) {
		t.Fatalf("expected load error, got %v", err)
	}
	if failing.saveCalls != 0 {
		t.Fatalf("Save must not be called when Load fails, got %d calls", failing.saveCalls)
	}
}

// refStore is a Store that keeps the map by reference instead of copying. It
// models a naive adapter and proves that masking never aliases persisted data:
// the store must still hold the real secret value after a successful update.
type refStore struct {
	values map[string]map[string]any
}

func (r *refStore) Load(_ context.Context, scope string) (map[string]any, error) {
	return r.values[scope], nil
}

func (r *refStore) Save(_ context.Context, scope string, values map[string]any) error {
	if r.values == nil {
		r.values = make(map[string]map[string]any)
	}
	r.values[scope] = values
	return nil
}

// TestUpdateMaskDoesNotAliasPersistedValues is the regression for the
// "original value unchanged" guarantee on the write path: even when the store
// keeps the saved map by reference, the admin-masked response must be a copy so
// the persisted secret stays real.
func TestUpdateMaskDoesNotAliasPersistedValues(t *testing.T) {
	store := &refStore{}
	svc := New(NewDefinition(mailScope()), store)

	got, err := svc.Update(context.Background(), "mail", map[string]any{
		"host":     "smtp.example.test",
		"password": "real-secret",
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if got["password"] != SecretMask {
		t.Fatalf("admin view must be masked, got %#v", got["password"])
	}
	if store.values["mail"]["password"] != "real-secret" {
		t.Fatalf("store must keep real secret value, got %#v", store.values["mail"]["password"])
	}
}
