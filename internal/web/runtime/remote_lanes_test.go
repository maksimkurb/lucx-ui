package runtime

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

type seenRequests struct {
	mu   sync.Mutex
	list []string
}

func (s *seenRequests) add(r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.list = append(s.list, r.Method+" "+r.URL.Path)
}

func (s *seenRequests) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.list)
}

func lanesRemote(t *testing.T, mode string) (*Remote, *seenRequests) {
	t.Helper()
	seen := &seenRequests{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.add(r)
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "clientIpsByGuid") {
			_, _ = w.Write([]byte(`{"success":true,"obj":{}}`))
			return
		}
		_, _ = w.Write([]byte(`{"success":true,"obj":[]}`))
	}))
	t.Cleanup(srv.Close)
	n := nodeForPlainServer(t, srv, "verify", "tok")
	n.InboundSyncMode = mode
	return NewRemote(n, nil), seen
}

// A node kept in lanes mode is read-only for this panel: no write ever leaves it.
func TestRemoteLanesNodeRefusesEveryWrite(t *testing.T) {
	r, seen := lanesRemote(t, "lanes")
	ctx := context.Background()
	ib := &model.Inbound{Id: 1, Tag: "in-1"}
	writes := map[string]error{
		"AddInbound":     r.AddInbound(ctx, ib),
		"DelInbound":     r.DelInbound(ctx, ib),
		"UpdateInbound":  r.UpdateInbound(ctx, ib, ib),
		"AddClient":      r.AddClient(ctx, ib, model.Client{Email: "a@x"}),
		"DeleteClient":   r.DeleteClient(ctx, "a@x"),
		"RestartXray":    r.RestartXray(ctx),
		"RestartPanel":   r.RestartPanel(ctx),
		"UpdatePanel":    r.UpdatePanel(ctx, false),
		"ResetAll":       r.ResetAllTraffics(ctx),
		"ResetClients":   r.ResetClientTraffics(ctx, []string{"a@x"}),
		"PushClientIps":  r.PushAllClientIps(ctx, nil),
		"PushGlobals":    r.PushGlobalClientTraffics(ctx, "g", nil),
		"ResetInbound":   r.ResetInboundTraffic(ctx, ib),
		"SubSortIndex":   r.SetInboundSubSortIndex(ctx, ib, 1),
		"ReconcileInbnd": func() error { _, err := r.ReconcileInbound(ctx, ib, true); return err }(),
	}
	for name, err := range writes {
		if !errors.Is(err, ErrLanesOnly) {
			t.Errorf("%s: err = %v, want ErrLanesOnly", name, err)
		}
	}
	if got := seen.count(); got != 0 {
		t.Fatalf("a lanes node received %d requests from writes: %v", got, seen.list)
	}
}

func TestRemoteLanesNodeStillReads(t *testing.T) {
	r, seen := lanesRemote(t, "lanes")
	ctx := context.Background()
	if _, err := r.ListInboundOptions(ctx); err != nil {
		t.Fatalf("ListInboundOptions: %v", err)
	}
	if _, err := r.FetchClientIpsByGuid(ctx); err != nil {
		t.Fatalf("a read that is a POST must still go through: %v", err)
	}
	if seen.count() != 2 {
		t.Fatalf("requests: %v", seen.list)
	}
}

func TestRemoteOtherModesStillWrite(t *testing.T) {
	for _, mode := range []string{"", "all", "selected"} {
		r, seen := lanesRemote(t, mode)
		if err := r.ResetAllTraffics(context.Background()); err != nil {
			t.Fatalf("mode %q: %v", mode, err)
		}
		if seen.count() != 1 {
			t.Fatalf("mode %q: requests %v", mode, seen.list)
		}
	}
}
