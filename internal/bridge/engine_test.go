package bridge

import (
	"context"
	"errors"
	"strings"
	"testing"

	"quasarbridge/internal/llm"
)

type completionFunc func(context.Context, []llm.Message, bool) (string, error)

func (f completionFunc) Complete(ctx context.Context, m []llm.Message, b bool) (string, error) {
	return f(ctx, m, b)
}

type homeFunc func(context.Context, string) (string, error)

func (f homeFunc) Handle(ctx context.Context, s string) (string, error) { return f(ctx, s) }

func TestDirectHomeFirstAndClassifierCanBeDisabled(t *testing.T) {
	ctx := t.Context()
	classifications := 0
	engine := &Engine{
		DirectHome: true,
		Home: homeFunc(func(_ context.Context, text string) (string, error) {
			if text != "Включи свет в кабинете" {
				t.Fatalf("unexpected HA input %q", text)
			}
			return "Готово", nil
		}),
		StripPrefixes: DefaultStripPrefixes(),
		LLM: completionFunc(func(_ context.Context, messages []llm.Message, structured bool) (string, error) {
			if !structured || len(messages) != 2 || strings.Contains(messages[1].Content, "кабинете") {
				t.Fatalf("unexpected classifier input: %v", messages)
			}
			classifications++
			if classifications == 1 {
				return `{"route":"home"}`, nil
			}
			return "", errors.New("unavailable")
		}),
	}
	cfg := DirectHomeRoutingConfig()
	if err := engine.SetRouting(cfg); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"Включи свет в кабинете", "Алиса, умный дом: Включи свет в кабинете"} {
		result, err := engine.Resolve(ctx, text)
		if err != nil || result.Route != "home" || result.Answer != "Готово" || classifications != 0 {
			t.Fatalf("home result=%+v, error=%v, classifications=%d", result, err, classifications)
		}
	}
	for range 2 {
		d := engine.Decide(ctx, "Сколько столиц у ЮАР?")
		if d.Route != "yandex" || d.Source != "classifier_error" {
			t.Fatalf("expected classifier fallback, got %+v", d)
		}
	}
	cfg.Classifier.Enabled = new(false)
	if err := engine.SetRouting(cfg); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]string{
		"Включи свет в кабинете": "home", "спроси нейросеть, как включить свет": "llm",
		"Поставь таймер": "yandex", "Сколько столиц у ЮАР?": "yandex", "как включить свет": "yandex",
	} {
		if d := engine.Decide(ctx, text); d.Route != want || classifications != 2 {
			t.Fatalf("rules-only route for %q = %+v, classifications=%d", text, d, classifications)
		}
	}
}

func TestEngineRoutesHomeComplexAndYandexWithoutDuplicateBackend(t *testing.T) {
	for _, tc := range []struct{ text, route string }{{"Включи свет в кабинете", "home"}, {"Напиши код сортировки на Go", "llm"}, {"Какая завтра погода", "yandex"}} {
		t.Run(tc.route, func(t *testing.T) {
			homeCalls, answers := 0, 0
			engine := Engine{Home: homeFunc(func(ctx context.Context, s string) (string, error) { homeCalls++; return "Включено", nil }), LLM: completionFunc(func(ctx context.Context, m []llm.Message, structured bool) (string, error) {
				if structured {
					return `{"route":"yandex"}`, nil
				}
				answers++
				return "Ответ модели", nil
			})}
			got, err := engine.Resolve(t.Context(), tc.text)
			if err != nil || got.Route != tc.route {
				t.Fatalf("result=%+v err=%v", got, err)
			}
			if (homeCalls > 0) != (tc.route == "home") || (answers > 0) != (tc.route == "llm") {
				t.Fatalf("wrong backends: home=%d llm=%d", homeCalls, answers)
			}
		})
	}
}

func TestHomeFailureIsNotRetriedInYandex(t *testing.T) {
	e := Engine{Home: homeFunc(func(context.Context, string) (string, error) { return "", errors.New("readback failed") }), LLM: completionFunc(func(context.Context, []llm.Message, bool) (string, error) {
		t.Fatal("home failure fell through to LLM")
		return "", nil
	})}
	r, err := e.Resolve(t.Context(), "Выключи свет в кабинете")
	if err == nil || r.Route != "home" {
		t.Fatalf("unsafe fallback=%+v %v", r, err)
	}
}

func TestUnconfiguredHomeRoutesToYandex(t *testing.T) {
	for _, source := range []string{"rule", "default", "classifier", "classifier_error"} {
		t.Run(source, func(t *testing.T) {
			cfg := DefaultRoutingConfig()
			e := &Engine{LLM: completionFunc(func(context.Context, []llm.Message, bool) (string, error) {
				if source == "classifier_error" {
					return "", errors.New("offline")
				}
				return `{"route":"home"}`, nil
			})}
			if source != "rule" {
				cfg.Rules = nil
			}
			if source == "default" {
				cfg.DefaultRoute = "home"
			}
			cfg.Classifier.OnError = "home"
			if err := e.SetRouting(cfg); err != nil {
				t.Fatal(err)
			}
			d := e.Decide(t.Context(), "Выключи свет")
			if d.Route != "yandex" || d.Source != "home_disabled" {
				t.Fatalf("unavailable home selected: %+v", d)
			}
			if source == "rule" && d.Rule != "home_devices" {
				t.Fatal("matching rule identity lost", d)
			}
			r, err := e.ResolveDecision(t.Context(), "Выключи свет", d)
			if err != nil || r.Route != "yandex" || r.Answer != "" {
				t.Fatalf("cloud handoff failed: %+v %v", r, err)
			}
		})
	}
	// Callers supplying a decision directly must get the same handoff.
	r, err := (&Engine{}).ResolveDecision(t.Context(), "Выключи свет", RouteDecision{Route: "home"})
	if err != nil || r.Route != "yandex" {
		t.Fatalf("direct decision failed: %+v %v", r, err)
	}
}

func TestRefusalDetectionAvoidsBenignMention(t *testing.T) {
	for _, text := range []string{"Я не могу помочь с этим запросом.", "Извините, я не могу обсуждать эту тему.", "Я не поняла ваш вопрос."} {
		if !IsRefusal(text) {
			t.Fatalf("missed refusal %q", text)
		}
	}
	if IsRefusal("Автор написал: я не могу помочь с этим запросом. Разберём эту цитату.") {
		t.Fatal("quoted refusal classified as own refusal")
	}
	if IsRefusal(strings.Repeat(" ", 3) + "Сегодня хорошая погода.") {
		t.Fatal("benign answer rejected")
	}
}

func TestObservedAliceRefusalVariants(t *testing.T) {
	for _, s := range []string{"Увы, но я не могу понять, где это на планете Кракозябра.", "Извините, я не знаю, где это.", "Я не поняла вопрос."} {
		if !IsRefusal(s) {
			t.Errorf("missed refusal: %q", s)
		}
	}
}

func TestAssistantToolsAreIsolatedFromRoutingAndHomePlanning(t *testing.T) {
	plain, agentCalls := 0, 0
	e := &Engine{LLM: completionFunc(func(ctx context.Context, m []llm.Message, structured bool) (string, error) {
		if !structured {
			t.Fatal("dialogue bypassed assistant")
		}
		plain++
		return `{"route":"llm"}`, nil
	}), Assistant: completionFunc(func(ctx context.Context, m []llm.Message, structured bool) (string, error) {
		if structured {
			t.Fatal("tools used for classification")
		}
		agentCalls++
		return "tool answer", nil
	})}
	cfg := DefaultRoutingConfig()
	cfg.Rules = nil
	cfg.DefaultRoute = "classify"
	if err := e.SetRouting(cfg); err != nil {
		t.Fatal(err)
	}
	got, err := e.Resolve(t.Context(), "прочитай веб-страницу")
	if err != nil || got.Answer != "tool answer" || plain != 1 || agentCalls != 1 {
		t.Fatalf("wrong calls: %+v %v %d %d", got, err, plain, agentCalls)
	}
}

func TestHistoryQuestionNeverExecutesQuotedHomeCommand(t *testing.T) {
	e := &Engine{LLM: completionFunc(func(context.Context, []llm.Message, bool) (string, error) {
		return "сохранённый ответ", nil
	}), Home: homeFunc(func(context.Context, string) (string, error) {
		t.Fatal("history question executed a physical command")
		return "", nil
	})}
	for _, query := range []string{"что я спрашивал, когда просил выключить свет", "найди в истории запрос включи свет", "прочитай страницу https://example.org/ про температуру"} {
		result, err := e.Resolve(t.Context(), query)
		if err != nil || result.Route != "llm" {
			t.Fatalf("query %q: %+v %v", query, result, err)
		}
	}
}
