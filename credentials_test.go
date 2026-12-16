package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCredentialStatus(t *testing.T) {
	var auth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		if !strings.HasSuffix(r.URL.Path, "/models") {
			t.Errorf("path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") == "Bearer bad" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer upstream.Close()

	app := &chatApp{}
	missing := app.credentialStatus(context.Background(), aiSettings{Active: providerOpenAI})
	if missing.State != "missing" {
		t.Fatalf("missing %+v", missing)
	}

	ok := app.credentialStatus(context.Background(), aiSettings{
		Active: providerOpenAI, OpenAIKey: "sk-test", OpenAIModel: "gpt-4o-mini", OpenAIBaseURL: upstream.URL,
	})
	if ok.State != "ok" || auth != "Bearer sk-test" {
		t.Fatalf("ok %+v auth %s", ok, auth)
	}

	rejected := app.credentialStatus(context.Background(), aiSettings{
		Active: providerOpenAI, OpenAIKey: "bad", OpenAIModel: "gpt-4o-mini", OpenAIBaseURL: upstream.URL,
	})
	if rejected.State != "rejected" {
		t.Fatalf("rejected %+v", rejected)
	}
}

func TestOpenAIModelFallsBackToProjectModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-4o"}]}`))
	}))
	defer upstream.Close()

	app := &chatApp{}
	blank := app.credentialStatus(context.Background(), aiSettings{
		Active: providerOpenAI, OpenAIKey: "sk-test", OpenAIBaseURL: upstream.URL,
	})
	if blank.State != "ok" || blank.Model != "gpt-4o" || !strings.Contains(blank.Detail, "gpt-4o") {
		t.Fatalf("blank model %+v", blank)
	}

	chosen := app.credentialStatus(context.Background(), aiSettings{
		Active: providerOpenAI, OpenAIKey: "sk-test", OpenAIModel: "gpt-4o-mini", OpenAIBaseURL: upstream.URL,
	})
	if chosen.State != "rejected" || !strings.Contains(chosen.Detail, "gpt-4o-mini") || !strings.Contains(chosen.Detail, "gpt-4o") {
		t.Fatalf("explicit model %+v", chosen)
	}
}

func TestSelectChatModel(t *testing.T) {
	model, err := selectChatModel("gpt-4o-mini", false, []string{"gpt-4o"})
	if err != nil || model != "gpt-4o" {
		t.Fatalf("fallback %q %v", model, err)
	}
	model, err = selectChatModel("gpt-4o", true, []string{"gpt-4o"})
	if err != nil || model != "gpt-4o" {
		t.Fatalf("explicit allowed %q %v", model, err)
	}
	if _, err = selectChatModel("gpt-4o-mini", true, []string{"gpt-4o"}); err == nil {
		t.Fatal("explicit denied model should fail")
	}
}
