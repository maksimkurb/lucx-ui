package service

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/nodetype"
	"github.com/mhsanaei/3x-ui/v3/internal/web/runtime"
)

func fakeModeNode(t *testing.T, f *fakeNodeHTTP, name, mode string, tags []string) *model.Node {
	t.Helper()
	hostPart, portStr, _ := strings.Cut(strings.TrimPrefix(f.srv.URL, "http://"), ":")
	port, _ := strconv.Atoi(portStr)
	n := &model.Node{
		Name: name, Scheme: "http", Address: hostPart, Port: port, BasePath: "/", ApiToken: "tok",
		Enable: true, Status: "online", AllowPrivateAddress: true, TlsVerifyMode: "verify",
		InboundSyncMode: mode, InboundTags: tags,
	}
	if err := database.GetDB().Create(n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func useRuntimeManager(t *testing.T) {
	t.Helper()
	runtime.SetManager(runtime.NewManager(runtime.LocalDeps{APIPort: func() int { return 0 }, SetNeedRestart: func() {}}))
	t.Cleanup(func() { runtime.SetManager(nil) })
}

// "selected" with no tags adopts nothing, yet the panel still pushes a global reset to the node.
func TestSelectedNodeWithoutTagsStillReceivesResetAll(t *testing.T) {
	poolTestDB(t)
	useRuntimeManager(t)
	f := newFakeNodeHTTP(t)
	fakeModeNode(t, f, "sel", "selected", nil)
	(&InboundService{}).propagateResetAllTrafficsToNodes()
	if f.hitCount("resetAllTraffics") == 0 {
		t.Fatal("the premise of the lanes mode: selected + no tags is not write-free")
	}
}

func TestLanesNodeIsSkippedByResetAll(t *testing.T) {
	poolTestDB(t)
	useRuntimeManager(t)
	f := newFakeNodeHTTP(t)
	fakeModeNode(t, f, "lanes", "lanes", nil)
	(&InboundService{}).propagateResetAllTrafficsToNodes()
	if got := f.hitCount("resetAllTraffics"); got != 0 {
		t.Fatalf("a lanes node must not be reset, got %d requests", got)
	}
}

func TestLanesNodeRefusesRestartAndUpdate(t *testing.T) {
	poolTestDB(t)
	useRuntimeManager(t)
	f := newFakeNodeHTTP(t)
	n := fakeModeNode(t, f, "lanes", "lanes", nil)
	s := &NodeService{}
	if err := s.RestartXray(context.Background(), n.Id); !errors.Is(err, runtime.ErrLanesOnly) {
		t.Fatalf("RestartXray: %v", err)
	}
	if err := s.RestartPanel(context.Background(), n.Id); !errors.Is(err, runtime.ErrLanesOnly) {
		t.Fatalf("RestartPanel: %v", err)
	}
	res, err := s.UpdatePanels([]int{n.Id}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range res {
		if r.OK {
			t.Fatalf("update must be refused: %+v", r)
		}
	}
	if f.hitCount("/") != 0 {
		t.Fatal("nothing may reach the node")
	}
}

func TestLanesNodeCannotHostInbounds(t *testing.T) {
	poolTestDB(t)
	n := &model.Node{Name: "lanes", Scheme: "http", Address: "10.0.0.1", Port: 2053, BasePath: "/", ApiToken: "t", Enable: true, InboundSyncMode: "lanes"}
	if err := database.GetDB().Create(n).Error; err != nil {
		t.Fatal(err)
	}
	ib := &model.Inbound{UserId: 1, NodeID: &n.Id, Tag: "in-9", Enable: true, Port: 9443, Protocol: model.VLESS, Settings: `{"clients":[]}`}
	_, _, err := (&InboundService{}).AddInbound(ib)
	if err == nil || !strings.Contains(err.Error(), "lanes") {
		t.Fatalf("adding an inbound to a lanes node must be refused with a clear reason: %v", err)
	}
	var count int64
	database.GetDB().Model(&model.Inbound{}).Count(&count)
	if count != 0 {
		t.Fatalf("no inbound row may be created: %d", count)
	}
}

func TestNodeNormalizeKeepsLanesModeAndDropsTags(t *testing.T) {
	poolTestDB(t)
	n := &model.Node{Name: "a", Address: "node.example.com", Port: 2053, InboundSyncMode: "lanes", InboundTags: []string{"x"}}
	if err := (&NodeService{}).normalize(n); err != nil {
		t.Fatal(err)
	}
	if n.InboundSyncMode != "lanes" || len(n.InboundTags) != 0 {
		t.Fatalf("normalize: %+v", n)
	}
}

func TestLanesNodeSnapshotIsEmptyAndNothingIsManaged(t *testing.T) {
	n := &model.Node{Id: 1, InboundSyncMode: "lanes"}
	snap := &runtime.TrafficSnapshot{Inbounds: []*model.Inbound{{Tag: "a"}, {Tag: "b"}}}
	FilterNodeSnapshot(n, snap)
	if len(snap.Inbounds) != 0 {
		t.Fatalf("a lanes node imports no inbound: %d", len(snap.Inbounds))
	}
	if !unmanagedTagPredicate(n)("a") {
		t.Fatal("a tag of a lanes node is never ours: absence must not read as deleted")
	}
	if NodeSyncsTraffic(n) || !NodeSyncsTraffic(&model.Node{InboundSyncMode: "selected"}) {
		t.Fatal("only lanes nodes skip the traffic sync")
	}
}

func TestNodeMutationRequestAcceptsLanesMode(t *testing.T) {
	for _, mode := range []string{"", "all", "selected", "lanes"} {
		n := (&NodeMutationRequest{InboundSyncMode: mode}).toNode()
		if n.InboundSyncMode != mode {
			t.Fatalf("mode %q lost: %q", mode, n.InboundSyncMode)
		}
	}
}

// Profile targets list the lanes a lanes-only node published in its hello, like any node.
func TestTargetsIncludeLanesOfALanesOnlyNode(t *testing.T) {
	poolTestDB(t)
	info := &nodetype.NodeInfo{
		NodeType: nodetype.TypeLucX,
		Pools:    []nodetype.HelloPool{{Id: 4, Name: "he"}},
		Lanes:    []nodetype.HelloLane{{InboundId: 7, Port: 51820, Lane: "spray", PoolId: 4}},
	}
	n := &model.Node{Name: "alpha", Address: "a.example.com", Port: 2053, Enable: true, InboundSyncMode: "lanes", Features: info.ToJSON()}
	if err := database.GetDB().Create(n).Error; err != nil {
		t.Fatal(err)
	}
	got, err := (&InboundLaneService{}).Targets()
	if err != nil || len(got) != 1 {
		t.Fatalf("targets: %v %+v", err, got)
	}
	g := got[0]
	if g.NodeId == nil || *g.NodeId != n.Id || g.NodeName != "alpha" || g.InboundId != 7 || g.Lane != "spray" || g.PoolName != "he" {
		t.Fatalf("target: %+v", g)
	}
}
