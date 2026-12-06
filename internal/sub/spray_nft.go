// Copyright (c) 2026 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package sub

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// sprayNft serves the client nft rules of a subscription: ?lane=, ?v6=0, ?pick=, ?interval=, ?wan=, ?listen=, ?s4=, ?fallback=1.
func (a *SUBController) sprayNft(c *gin.Context) {
	q := func(k string) int { v, _ := strconv.Atoi(c.Query(k)); return v }
	format := c.DefaultQuery("format", "nft")
	if format != "nft" && format != "openwrt" {
		c.String(http.StatusBadRequest, "format must be nft or openwrt")
		return
	}
	req := service.SprayRulesRequest{
		Format: format, V6: c.Query("v6") != "0", Pick: c.Query("pick"), IntervalSec: q("interval"),
		WanDev: c.Query("wan"), ClientListen: q("listen"), S4: q("s4"),
	}
	b, err := (&service.SprayRulesService{}).ForSubId(c.Param("subid"), q("lane"), req)
	if err != nil {
		c.String(http.StatusNotFound, "not found")
		return
	}
	body := b.Nft
	if c.Query("fallback") == "1" && b.Fallback != "" {
		body = b.Fallback
	}
	c.Header("Content-Type", "text/plain; charset=utf-8")
	c.String(http.StatusOK, body)
}

// sprayJSON serves the lanes of a subscription as spray.json, which an AWG outbound of another panel reads.
func (a *SUBController) sprayJSON(c *gin.Context) {
	inbound, _ := strconv.Atoi(c.Query("inbound"))
	doc, err := service.SprayDocForSub(c.Param("subid"), inbound, time.Now().Unix())
	if err != nil {
		c.String(http.StatusNotFound, "not found")
		return
	}
	c.JSON(http.StatusOK, doc)
}

// sprayScript serves the one-file installer of the rules of a subscription: ?lane=, ?v6=0, ?pick=, ?interval=, ?wan=, ?listen=, ?s4=.
func (a *SUBController) sprayScript(c *gin.Context) {
	q := func(k string) int { v, _ := strconv.Atoi(c.Query(k)); return v }
	req := service.SprayRulesRequest{
		Format: "nft", SubId: c.Param("subid"), LaneId: q("lane"), V6: c.Query("v6") != "0", Pick: c.Query("pick"), IntervalSec: q("interval"),
		WanDev: c.Query("wan"), ClientListen: q("listen"), S4: q("s4"), Host: c.Request.Host,
	}
	body, err := (&service.SprayRulesService{}).BuildInstaller(req, time.Now().Unix())
	if err != nil {
		c.String(http.StatusNotFound, "not found")
		return
	}
	c.Header("Content-Type", "text/x-shellscript; charset=utf-8")
	c.String(http.StatusOK, body)
}
