package market

import (
	"encoding/json"
	"testing"
)

func TestVerifyCatalogAcceptsPHPKeyOrder(t *testing.T) {
	// P1 regression: the signer uses v11's non-alphabetical key order
	// (id,slug,title,version,...). The verifier must not re-encode through
	// Go's map (which sorts keys); it must preserve insertion order the way
	// PHP json_encode does.
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))

	if !VerifyCatalog(raw, pub) {
		t.Fatal("VerifyCatalog = false, want true for a PHP-key-order RS256 signature")
	}
}

func TestVerifyCatalogRejectsTamperedItems(t *testing.T) {
	key, pub := generateRSAKey(t)
	// Sign over "myplug", then serve "evilplug" items under the same signature.
	good := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	sig := signatureOf(t, good)
	swapped := []byte(`{"sig_alg":"RS256","items":[` + phpItemJSON("cat-1", "evilplug") + `],"signature":"` + sig + `"}`)

	if VerifyCatalog(swapped, pub) {
		t.Fatal("VerifyCatalog = true, want false for swapped items under the original signature")
	}
}

func TestVerifyCatalogRejectsWrongKey(t *testing.T) {
	key, _ := generateRSAKey(t)
	_, otherPub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))

	if VerifyCatalog(raw, otherPub) {
		t.Fatal("VerifyCatalog = true, want false for a different public key")
	}
}

func TestVerifyCatalogRejectsBadInput(t *testing.T) {
	validKey, pub := generateRSAKey(t)
	valid := signCatalogPHP(t, validKey, itemsJSON(phpItemJSON("cat-1", "myplug")))

	cases := []struct {
		name string
		raw  []byte
		key  string
	}{
		{"nil body", nil, pub},
		{"empty key", valid, ""},
		{"empty items", []byte(`{"sig_alg":"RS256","items":[],"signature":"x"}`), pub},
		{"wrong algorithm", []byte(`{"sig_alg":"HS256","items":[` + phpItemJSON("cat-1", "myplug") + `],"signature":"x"}`), pub},
		{"non-string signature", []byte(`{"sig_alg":"RS256","items":[` + phpItemJSON("cat-1", "myplug") + `],"signature":123}`), pub},
		{"non-string sig_alg", []byte(`{"sig_alg":123,"items":[` + phpItemJSON("cat-1", "myplug") + `],"signature":"eA=="}`), pub},
		{"invalid base64", []byte(`{"sig_alg":"RS256","items":[` + phpItemJSON("cat-1", "myplug") + `],"signature":"not base64!!"}`), pub},
		{"garbage public key", valid, "not a pem"},
		{"items not an array", []byte(`{"sig_alg":"RS256","items":{},"signature":"eA=="}`), pub},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if VerifyCatalog(c.raw, c.key) {
				t.Fatal("VerifyCatalog = true, want false")
			}
		})
	}
}

func TestVerifyCatalogNullSigAlgDefaultsRS256(t *testing.T) {
	key, pub := generateRSAKey(t)
	// v11: an absent/null sig_alg defaults to RS256 (the `?? 'RS256'` coalesce).
	good := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	sig := signatureOf(t, good)
	body := []byte(`{"sig_alg":null,"items":[` + phpItemJSON("cat-1", "myplug") + `],"signature":"` + sig + `"}`)

	if !VerifyCatalog(body, pub) {
		t.Fatal("VerifyCatalog = false, want true when sig_alg is null (defaults to RS256)")
	}
}

func TestVerifyCatalogRejectsNonStringSigAlg(t *testing.T) {
	key, pub := generateRSAKey(t)
	// v11 casts a non-string sig_alg to a string, which can never equal RS256.
	good := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	sig := signatureOf(t, good)
	body := []byte(`{"sig_alg":123,"items":[` + phpItemJSON("cat-1", "myplug") + `],"signature":"` + sig + `"}`)

	if VerifyCatalog(body, pub) {
		t.Fatal("VerifyCatalog = true, want false for a non-string sig_alg")
	}
}

// signatureOf extracts the base64 signature string from a signed body.
func signatureOf(t *testing.T, body []byte) string {
	t.Helper()
	var env struct {
		Signature string `json:"signature"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("unmarshal signature: %v", err)
	}
	return env.Signature
}

func TestCompactJSONPreservesKeyOrder(t *testing.T) {
	in := `{"id":"a","slug":"b","cms_compat":{"min":"1","max":""},"items":[1,2,3]}`
	out, err := compactJSONPreservingOrder([]byte(in))
	if err != nil {
		t.Fatalf("compactJSONPreservingOrder: %v", err)
	}
	want := `{"id":"a","slug":"b","cms_compat":{"min":"1","max":""},"items":[1,2,3]}`
	if string(out) != want {
		t.Fatalf("compact = %s, want %s", out, want)
	}
}
