package push

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/watcher"
)

func TestProviderNoticeUsesDeviceLanguageTimeAndComputer(t *testing.T) {
	n := watcher.ProviderNotice{Provider: "claude", Since: time.Date(2027, 1, 1, 0, 46, 0, 0, time.UTC), Until: time.Now().Add(time.Hour)}
	r := registration{serverRef: "s1", locale: "zh-Hans", zone: "Asia/Shanghai"}
	m := providerMessage(n, r)
	if !strings.Contains(m.Body, "08:46") || !strings.Contains(m.Body, "限流") || m.Data["screen"] != "providers" || m.Data["server_id"] != "s1" || m.Priority != "high" {
		t.Fatalf("%+v", m)
	}
	n.Ended = n.Since.Add(time.Hour)
	r.locale = "en"
	back := providerMessage(n, r)
	if back.Title != "Claude is back" || back.CollapseID != m.CollapseID || back.Priority != "default" {
		t.Fatalf("%+v", back)
	}
}

func TestScheduledPreviewHidesSecretsBeforeShortening(t *testing.T) {
	for text, want := range map[string]string{
		"Build 1.2 passed. Private details.": "Build 1.2 passed.",
		"不能登录！下一句":                           "不能登录！",
		"token=example-hidden-value 原因未知。详情": "token=••• 原因未知。",
		strings.Repeat("雨", 120):             strings.Repeat("雨", 107) + "...",
	} {
		if got := scheduledPreview(text); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestScheduledPushMasksBeforeWritingTheWirePayload(t *testing.T) {
	c := New()
	c.SetRegistration("only", "local-only", "computer")
	c.SetDevice("only", "android", "zh-CN", "Asia/Shanghai", true)
	calls := 0
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		payload, err := io.ReadAll(req.Body)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(payload), "never-visible") || !strings.Contains(string(payload), "失败") {
			t.Fatal("preview exposed private data or omitted failure status")
		}
		return pushResponse(http.StatusOK, `{"data":{"status":"ok"}}`), nil
	})
	for _, body := range []string{
		"Request failed. never-visible",
		"No access\nnever-visible",
		"Unavailable at https://example.invalid/file?sig=never-visible",
		"Install ExpoPushToken[never-visible]",
		"Try mewla://settings?p=never-visible",
		strings.Repeat("a", 97) + " sk-" + strings.Repeat("never-visible", 4),
		"Bearer " + strings.Repeat("never-visible", 3),
		"-----BEGIN PRIVATE KEY-----\nnever-visible\n-----END PRIVATE KEY-----",
	} {
		if err := c.NotifyScheduledResult("同步 token=never-visible", "failed", "thread", "result", body); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 8 {
		t.Fatalf("sent %d previews", calls)
	}
}
