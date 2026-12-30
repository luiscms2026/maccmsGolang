package ssrwire

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func browserFirstScreen(t *testing.T, addr string) {
	if os.Getenv("SSR_TEST_CHROMIUM") != "1" {
		return
	}
	t.Helper()
	const browser = "http://127.0.0.1:9222"
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPut, browser+"/json/new?about:blank", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var target struct{ WebSocketDebuggerURL string }
	if err := json.NewDecoder(response.Body).Decode(&target); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(target.WebSocketDebuggerURL, "ws://127.0.0.1:9222/devtools/page/") {
		t.Fatal("unexpected browser endpoint")
	}
	conn, err := websocket.Dial(target.WebSocketDebuggerURL, "", browser)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(45 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var nodeID int
	sequence := 0
	call := func(method string, params map[string]any) string {
		sequence++
		if err := websocket.JSON.Send(conn, map[string]any{"id": sequence, "method": method, "params": params}); err != nil {
			t.Fatal(err)
		}
		for {
			var msg struct {
				ID     int
				Error  json.RawMessage
				Result struct {
					OuterHTML string
					ErrorText string
					Root      struct{ NodeID int }
				}
			}
			if err := websocket.JSON.Receive(conn, &msg); err != nil {
				t.Fatal(err)
			}
			if msg.ID == sequence {
				if len(msg.Error) > 0 || msg.Result.ErrorText != "" {
					t.Fatalf("browser failed: %s", method)
				}
				if method == "DOM.getDocument" {
					nodeID = msg.Result.Root.NodeID
				}
				return msg.Result.OuterHTML
			}
		}
	}
	call("Page.enable", map[string]any{})
	call("Emulation.setScriptExecutionDisabled", map[string]any{"value": true})
	for _, width := range []int{390, 1280} {
		call("Emulation.setDeviceMetricsOverride", map[string]any{"width": width, "height": 844, "mobile": width < 640, "deviceScaleFactor": 1})
		for _, path := range []string{"/", "/vod", "/type/film", "/movie/42.html", "/play/42/1/1", "/search?wd=合成", "/search?wd=不存在"} {
			call("Page.navigate", map[string]any{"url": "http://" + addr + path})
			for {
				var event struct{ Method string }
				if err := websocket.JSON.Receive(conn, &event); err != nil {
					t.Fatal(err)
				}
				if event.Method == "Page.loadEventFired" {
					break
				}
			}
			call("DOM.getDocument", map[string]any{"depth": 0})
			markup := call("DOM.getOuterHTML", map[string]any{"nodeId": nodeID})
			_, body, found := strings.Cut(markup, "<body")
			if !found || !strings.Contains(body, "href=") || strings.Contains(body, "隐藏影片") || strings.Contains(body, "合成影片") == strings.Contains(path, "不存在") {
				t.Errorf("browser %d %s missing SSR body", width, path)
			}
		}
	}
	call("Page.close", map[string]any{})
}
