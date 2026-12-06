package service

import (
	"testing"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

// TestNodeDelete_BlocksWhenInboundsAttached guards DB-002: a node that still
// owns inbounds must not be deletable (which would orphan those inbounds with a
// dangling node_id), while a node with none deletes cleanly together with its
// traffic baselines.
func TestNodeDelete_BlocksWhenInboundsAttached(t *testing.T) {
	db := initTrafficTestDB(t)
	svc := &NodeService{}

	node := &model.Node{Name: "n1"}
	if err := db.Create(node).Error; err != nil {
		t.Fatalf("create node: %v", err)
	}
	createNodeInbound(t, db, node.Id, "n1-in-443", 443)

	// With an inbound attached, Delete must fail and leave node + inbound intact.
	if err := svc.Delete(node.Id); err == nil {
		t.Fatal("Delete should fail while an inbound is still attached")
	}
	var nodeCnt, ibCnt int64
	db.Model(&model.Node{}).Where("id = ?", node.Id).Count(&nodeCnt)
	db.Model(&model.Inbound{}).Where("node_id = ?", node.Id).Count(&ibCnt)
	if nodeCnt != 1 || ibCnt != 1 {
		t.Fatalf("after blocked delete: node=%d inbound=%d, want 1/1", nodeCnt, ibCnt)
	}

	// Detach the inbound and seed a traffic baseline; Delete now succeeds and
	// cleans the baseline.
	if err := db.Where("node_id = ?", node.Id).Delete(&model.Inbound{}).Error; err != nil {
		t.Fatalf("detach inbound: %v", err)
	}
	if err := db.Create(&model.NodeClientTraffic{NodeId: node.Id, Email: "gone"}).Error; err != nil {
		t.Fatalf("seed baseline: %v", err)
	}
	if err := svc.Delete(node.Id); err != nil {
		t.Fatalf("Delete (no inbounds attached): %v", err)
	}
	var baseCnt int64
	db.Model(&model.Node{}).Where("id = ?", node.Id).Count(&nodeCnt)
	db.Model(&model.NodeClientTraffic{}).Where("node_id = ?", node.Id).Count(&baseCnt)
	if nodeCnt != 0 || baseCnt != 0 {
		t.Fatalf("after delete: node=%d baseline=%d, want 0/0", nodeCnt, baseCnt)
	}
}

// TestNodeDeleteKeepingRemoteInbounds covers #5530: the node goes away with its
// inbound rows here, while another node's inbounds stay untouched.
func TestNodeDeleteKeepingRemoteInbounds(t *testing.T) {
	db := initTrafficTestDB(t)
	svc := &NodeService{}

	gone := &model.Node{Name: "gone"}
	kept := &model.Node{Name: "kept"}
	for _, n := range []*model.Node{gone, kept} {
		if err := db.Create(n).Error; err != nil {
			t.Fatalf("create node: %v", err)
		}
	}
	createNodeInbound(t, db, gone.Id, "gone-in-443", 443)
	createNodeInbound(t, db, gone.Id, "gone-in-8443", 8443)
	createNodeInbound(t, db, kept.Id, "kept-in-443", 1443)

	if _, err := svc.DeleteKeepingRemoteInbounds(gone.Id); err != nil {
		t.Fatalf("DeleteKeepingRemoteInbounds: %v", err)
	}
	var nodeCnt, goneIb, keptIb int64
	db.Model(&model.Node{}).Where("id = ?", gone.Id).Count(&nodeCnt)
	db.Model(&model.Inbound{}).Where("node_id = ?", gone.Id).Count(&goneIb)
	db.Model(&model.Inbound{}).Where("node_id = ?", kept.Id).Count(&keptIb)
	if nodeCnt != 0 || goneIb != 0 || keptIb != 1 {
		t.Fatalf("node=%d goneInbounds=%d keptInbounds=%d, want 0/0/1", nodeCnt, goneIb, keptIb)
	}
}

// TestForgetNodeInboundsLeavesNodeClean: forgetting rows must not queue a
// delete for the node, unlike a normal inbound delete.
func TestForgetNodeInboundsLeavesNodeClean(t *testing.T) {
	db := initTrafficTestDB(t)
	node := &model.Node{Name: "n1"}
	if err := db.Create(node).Error; err != nil {
		t.Fatalf("create node: %v", err)
	}
	createNodeInbound(t, db, node.Id, "n1-in-443", 443)

	if _, err := (&InboundService{}).ForgetNodeInbounds(node.Id); err != nil {
		t.Fatalf("ForgetNodeInbounds: %v", err)
	}
	var got model.Node
	if err := db.First(&got, node.Id).Error; err != nil {
		t.Fatalf("reload node: %v", err)
	}
	if got.ConfigDirty {
		t.Fatal("forgetting inbounds marked the node dirty, so a later sync would delete them on the node")
	}
}
