package urlrulepage

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

func TestNilService(t *testing.T) {
	s := New(nil)
	if _, err := s.Parse(context.Background(), "/vod/1.html"); err != urlrule.ErrMiss {
		t.Fatalf("nil parse err = %v, want ErrMiss", err)
	}
	if _, err := s.Build(context.Background(), urlrule.KindVod, urlrule.Params{"id": int64(1)}); err != urlrule.ErrUnknownKind {
		t.Fatalf("nil build err = %v, want ErrUnknownKind", err)
	}
}
