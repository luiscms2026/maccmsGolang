package sitemaps

import (
	"bytes"
	"encoding/json"
	"io"

	"github.com/gin-gonic/gin"
)

// emptyBody reports whether the POST /admin/sitemaps/build body carries no
// data, mirroring v11 `(array)$this->request->post() === []`: an absent or
// whitespace-only body, an empty JSON object `{}` and a JSON null all count as
// empty; any object key, array element, scalar value or malformed body is
// non-empty and writes a 422 validation_failed response (returning false).
func (a *SitemapsApi) emptyBody(c *gin.Context) bool {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		a.invalid(c)
		return false
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return true
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		// Not a JSON object (array/scalar/malformed) → non-empty data → 422.
		a.invalid(c)
		return false
	}
	if len(m) == 0 {
		// `{}` or JSON null → no data.
		return true
	}
	a.invalid(c)
	return false
}
