// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"syscall"
	"testing"
)

func TestAwgHTTPProbeAcceptsOnlyAnOpenInternetAnswer(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		ok     bool
	}{
		{"204", http.StatusNoContent, true},
		{"200", http.StatusOK, true},
		{"captive redirect", http.StatusFound, false},
		{"server error", http.StatusBadGateway, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", "http://login.invalid/")
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			got, _, err := awgHTTPProbe(context.Background(), "awgo-1", srv.URL, nil)
			if (err == nil) != tc.ok || got != tc.status {
				t.Fatalf("status %d err %v", got, err)
			}
		})
	}
}

func TestAwgHTTPProbeFailsWhenNothingAnswers(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, _, err := awgHTTPProbe(context.Background(), "awgo-1", url, nil); err == nil {
		t.Fatal("a closed port must fail the test")
	}
}

func TestAwgHTTPProbeBindsTheSocketToTheInterface(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	var bound string
	_, _, err := awgHTTPProbe(context.Background(), "awgo-6", srv.URL, func(ifname string) func(string, string, syscall.RawConn) error {
		bound = ifname
		return nil
	})
	if err != nil || bound != "awgo-6" {
		t.Fatalf("bound %q err %v", bound, err)
	}
}
