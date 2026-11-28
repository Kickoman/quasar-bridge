package home

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestAssistUsesBuiltInAgentAndReturnsSpokenResponse(t *testing.T) {
	var actions atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			t.Error("missing authorization")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /api/":
			_, _ = w.Write([]byte(`{"message":"API running."}`))
		case "POST /api/conversation/process":
			var request map[string]string
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil ||
				request["agent_id"] != "conversation.home_assistant" || request["language"] != "ru" ||
				request["text"] != "Включи свет" {
				t.Errorf("unexpected Assist request: %v, %v", request, err)
			}
			actions.Add(1)
			_, _ = w.Write([]byte(`{"response":{"response_type":"error","speech":{"plain":{"speech":"Нет подходящих устройств."}}}}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	assist, err := NewAssist(server.URL+"/", "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if err := assist.Check(t.Context()); err != nil || actions.Load() != 0 {
		t.Fatalf("backend check: %v, actions=%d", err, actions.Load())
	}
	answer, err := assist.Handle(t.Context(), "Включи свет")
	if err != nil || answer != "Нет подходящих устройств." || actions.Load() != 1 {
		t.Fatalf("answer=%q, error=%v, actions=%d", answer, err, actions.Load())
	}
}

func TestAssistDoesNotFollowRedirectsOrRetryActions(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "/elsewhere", http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	assist, err := NewAssist(server.URL, "test-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = assist.Handle(t.Context(), "Включи свет"); err == nil || requests.Load() != 1 {
		t.Fatalf("error=%v, requests=%d", err, requests.Load())
	}
}
