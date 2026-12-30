package rsspage

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rssfeed"
)

func TestNilFeedNotFound(t *testing.T) {
	s := New(nil)
	if _, err := s.Feed(context.Background(), "index", "", nil, ""); err != rssfeed.ErrNotFound {
		t.Fatalf("nil feed err = %v, want ErrNotFound", err)
	}
}
