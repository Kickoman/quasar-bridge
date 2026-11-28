package home

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Assist struct {
	baseURL string
	token   string
	client  *http.Client
}

func NewAssist(baseURL, token string) (*Assist, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery {
		return nil, errors.New("invalid QUASAR_HOME_ASSIST_URL")
	}
	if strings.TrimSpace(token) == "" || strings.ContainsAny(token, "\r\n") {
		return nil, errors.New("invalid or missing QUASAR_HOME_ASSIST_TOKEN")
	}
	return &Assist{
		baseURL: strings.TrimRight(u.String(), "/"),
		token:   token,
		client: &http.Client{
			Timeout: 5 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (a *Assist) Check(ctx context.Context) error {
	_, err := a.request(ctx, http.MethodGet, "/api/", nil)
	return err
}

func (a *Assist) Handle(ctx context.Context, text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "Скажите команду для умного дома.", nil
	}
	body, err := json.Marshal(map[string]string{
		"text": text, "language": "ru", "agent_id": "conversation.home_assistant",
	})
	if err != nil {
		return "", err
	}
	data, err := a.request(ctx, http.MethodPost, "/api/conversation/process", body)
	if err != nil {
		return "", err
	}
	var result struct {
		Response struct {
			Speech struct {
				Plain struct {
					Speech string `json:"speech"`
				} `json:"plain"`
			} `json:"speech"`
		} `json:"response"`
	}
	if json.Unmarshal(data, &result) != nil {
		return "", errors.New("invalid Home Assistant Assist response")
	}
	answer := strings.TrimSpace(result.Response.Speech.Plain.Speech)
	if answer == "" {
		return "", errors.New("Home Assistant Assist response has no speech")
	}
	return answer, nil
}

func (a *Assist) request(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("cannot build Home Assistant Assist request")
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return nil, errors.New("Home Assistant Assist connection failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Home Assistant Assist returned HTTP %d", resp.StatusCode)
	}
	const maxResponse = 256 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return nil, errors.New("cannot read Home Assistant Assist response")
	}
	return data, nil
}
