package quasarsync

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRelayPatchesOnlySyncVoiceSettings(t *testing.T) {
	const upstreamBody = `{"status":"ok","config":{"account_config":{"keep":90071992547409931234},"system_config":{"other":true,"voiceDialogSettings":{"uniProxyPreferQuic":true,"uniProxyQuicUrl":"https://quic.example","locale":"ru"}}}}`
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "Bearer test" {
			t.Error("authorization wasn't passed through")
		}
		if req.URL.Path == "/get_sync_info" && (req.URL.RawQuery != "platform=mini2" || req.Header.Get("If-None-Match") != "") {
			t.Error("incorrect sync request")
		}
		w.Header().Set("ETag", "upstream-tag")
		_, _ = io.WriteString(w, upstreamBody)
	}))
	defer origin.Close()
	endpoint, err := url.Parse(origin.URL)
	if err != nil {
		t.Fatal(err)
	}
	relay := newRelay(endpoint)
	server := httptest.NewServer(relay)
	defer server.Close()
	for _, path := range []string{"/get_sync_info?platform=mini2", "/get_sync_info?platform=mini2", "/other"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer test")
		req.Header.Set("If-None-Match", "old-tag")
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("response HTTP %d: %v", resp.StatusCode, err)
		}
		if path == "/other" {
			if string(body) != upstreamBody || resp.Header.Get("ETag") != "upstream-tag" {
				t.Fatal("an unrelated reply changed")
			}
			continue
		}
		var doc struct {
			Config struct {
				System struct {
					Voice map[string]json.RawMessage `json:"voiceDialogSettings"`
				} `json:"system_config"`
			} `json:"config"`
		}
		if err := json.Unmarshal(body, &doc); err != nil {
			t.Fatal(err)
		}
		voice := doc.Config.System.Voice
		if string(voice["uniProxyPreferQuic"]) != "false" || voice["uniProxyQuicUrl"] != nil ||
			string(voice["locale"]) != `"ru"` || !strings.Contains(string(body), "90071992547409931234") ||
			resp.Header.Get("ETag") != "" {
			t.Fatalf("unexpected patched reply: %s", body)
		}
	}
	if relay.Updated() != 2 {
		t.Fatalf("updated %d sync responses", relay.Updated())
	}
}
