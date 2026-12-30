package initialize

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func checkPublishingAndSettings(test *testing.T, db *gorm.DB, router *gin.Engine, super, editor string) {
	test.Helper()
	send := func(method, path, body string, want int) string {
		request := httptest.NewRequest(method, "/admin/"+path, strings.NewReader(body))
		request.Header.Set("x-token", super)
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, request)
		if recorder.Code != want {
			test.Fatalf("%s %s returned %d, want %d", method, path, recorder.Code, want)
		}
		return recorder.Body.String()
	}
	if bizDo(router, "GET", "/admin/config/oauth", editor).Code != 403 {
		test.Fatal("oauth settings exposed to editor")
	}
	const marker = "synthetic-not-for-response"
	for _, payload := range []string{`{"github_client_secret":"` + marker + `","qq_status":true}`, `{"github_client_secret":"********"}`} {
		body := send("PUT", "config/oauth", payload, 200)
		if strings.Contains(body, marker) || !strings.Contains(body, "********") {
			test.Fatal("secret mask not enforced")
		}
	}
	values, err := oauthSettings(db).Get(test.Context(), "oauth")
	if err != nil || values["github_client_secret"] != marker {
		test.Fatal("masked patch replaced stored secret")
	}
	send("PUT", "config/oauth", `{"qq_status":false,"unknown":1}`, 422)
	if !strings.Contains(send("GET", "config/oauth", "", 200), `"qq_status":true`) {
		test.Fatal("invalid settings patch was partially persisted")
	}
	store := RustFSObjectStore()
	for _, dir := range []string{"default", "example", "example-two"} {
		if err := store.Put(test.Context(), "templates/"+dir+"/probe", []byte("synthetic")); err != nil {
			test.Fatal("seed template")
		}
	}
	send("DELETE", "templates/default", "", 422)
	send("POST", "templates/default/restore-builtin", "", 200)
	send("POST", "templates/example/restore-builtin", "", 422)
	if err := db.Exec("INSERT INTO site(name,template_dir) VALUES ('synthetic','example')").Error; err != nil {
		test.Fatal(err)
	}
	send("DELETE", "templates/example", "", 422)
	if err := db.Exec("UPDATE site SET template_dir='' WHERE name='synthetic'").Error; err != nil {
		test.Fatal(err)
	}
	send("DELETE", "templates/example", "", 200)
	for dir, want := range map[string]bool{"default": false, "example": false, "example-two": true} {
		found, err := store.Exists(test.Context(), "templates/"+dir+"/probe")
		if err != nil || found != want {
			test.Fatalf("theme boundary %s", dir)
		}
	}
}
