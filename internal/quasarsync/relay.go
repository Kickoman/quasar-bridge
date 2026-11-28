package quasarsync

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"sync/atomic"
	"time"
)

const (
	Address = "127.0.0.1:18794"
	URL     = "http://" + Address
)

type Relay struct {
	proxy   *httputil.ReverseProxy
	updated atomic.Uint64
}

func New() *Relay {
	return newRelay(&url.URL{Scheme: "https", Host: "quasar.yandex.net"})
}

func newRelay(upstream *url.URL) *Relay {
	relay := &Relay{}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 20 * time.Second
	relay.proxy = &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(request *httputil.ProxyRequest) {
			request.SetURL(upstream)
			if isSync(request.Out) {
				request.Out.Header.Set("Accept-Encoding", "identity")
				request.Out.Header.Del("If-None-Match")
				request.Out.Header.Del("If-Modified-Since")
			}
		},
		ModifyResponse: relay.modifyResponse,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			slog.Warn("quasar_sync_upstream_unavailable")
			http.Error(w, "Quasar upstream unavailable", http.StatusBadGateway)
		},
	}
	return relay
}

func (r *Relay) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.proxy.ServeHTTP(w, req)
}

func (r *Relay) Updated() uint64 { return r.updated.Load() }

func isSync(req *http.Request) bool {
	return req.Method == http.MethodGet && req.URL.Path == "/get_sync_info"
}

func (r *Relay) modifyResponse(resp *http.Response) error {
	if !isSync(resp.Request) || resp.StatusCode != http.StatusOK {
		return nil
	}
	if encoding := resp.Header.Get("Content-Encoding"); encoding != "" && encoding != "identity" {
		slog.Warn("quasar_sync_unexpected_encoding")
		return nil
	}
	const maxConfig = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxConfig+1))
	if err != nil {
		return err
	}
	if len(raw) > maxConfig {
		resp.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(raw), resp.Body), resp.Body}
		slog.Warn("quasar_sync_configuration_too_large")
		return nil
	}
	_ = resp.Body.Close()
	patched, ok := patchVoiceSettings(raw)
	if !ok {
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		slog.Warn("quasar_sync_voice_settings_missing")
		return nil
	}
	resp.Body = io.NopCloser(bytes.NewReader(patched))
	resp.ContentLength = int64(len(patched))
	for _, name := range []string{"ETag", "Last-Modified", "Content-Encoding", "Content-MD5", "Digest"} {
		resp.Header.Del(name)
	}
	resp.Header.Set("Content-Length", strconv.Itoa(len(patched)))
	slog.Info("quasar_sync_voice_settings_applied", "count", r.updated.Add(1))
	return nil
}

func patchVoiceSettings(raw []byte) ([]byte, bool) {
	type object = map[string]json.RawMessage
	var body, config, system, voice object
	if json.Unmarshal(raw, &body) != nil || !bytes.Equal(bytes.TrimSpace(body["status"]), []byte(`"ok"`)) ||
		json.Unmarshal(body["config"], &config) != nil ||
		json.Unmarshal(config["system_config"], &system) != nil || system == nil ||
		json.Unmarshal(system["voiceDialogSettings"], &voice) != nil || voice == nil {
		return nil, false
	}
	voice["uniProxyPreferQuic"] = json.RawMessage("false")
	delete(voice, "uniProxyQuicUrl")
	system["voiceDialogSettings"], _ = json.Marshal(voice)
	config["system_config"], _ = json.Marshal(system)
	body["config"], _ = json.Marshal(config)
	output, err := json.Marshal(body)
	return output, err == nil
}
