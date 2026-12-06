package controller

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

func TestAwgOutboundListMarksATunnelOfASubscription(t *testing.T) {
	dbDir := t.TempDir()
	t.Setenv("XUI_DB_FOLDER", dbDir)
	if err := database.InitDB(filepath.Join(dbDir, "x-ui.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.CloseDB() })
	sub := &model.OutboundSubscription{Remark: "My provider", Url: "https://example.com/sub/x", Enabled: true}
	if err := database.GetDB().Create(sub).Error; err != nil {
		t.Fatal(err)
	}
	for _, o := range []*model.AwgOutbound{
		{Tag: "p-home", Enable: false, Settings: "{}", SubscriptionId: sub.Id, SubscriptionKey: "amneziawg:secret@h:1"},
		{Tag: "mine", Enable: false, Settings: "{}"},
	} {
		if err := database.GetDB().Create(o).Error; err != nil {
			t.Fatal(err)
		}
	}
	gin.SetMode(gin.TestMode)
	router := gin.New()
	NewAwgOutboundController(router.Group("/awg"))
	resp := httptest.NewRecorder()
	router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/awg/list", nil))
	if resp.Code != http.StatusOK {
		t.Fatalf("status %d", resp.Code)
	}
	if strings.Contains(resp.Body.String(), "secret") {
		t.Fatalf("the entry key carries the client key and must not be sent: %s", resp.Body.String())
	}
	var body struct {
		Obj []struct {
			Tag                string `json:"tag"`
			SubscriptionId     int    `json:"subscriptionId"`
			SubscriptionRemark string `json:"subscriptionRemark"`
		} `json:"obj"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil || len(body.Obj) != 2 {
		t.Fatalf("%v %s", err, resp.Body.String())
	}
	for _, r := range body.Obj {
		managed := r.Tag == "p-home"
		if managed != (r.SubscriptionId == sub.Id) || managed != (r.SubscriptionRemark == "My provider") {
			t.Fatalf("row %+v", r)
		}
	}
}
