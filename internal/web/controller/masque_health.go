// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package controller

import (
	"github.com/mhsanaei/3x-ui/v3/internal/lucx/masquehealth"

	"github.com/gin-gonic/gin"
)

// MasqueHealthView is the GET /masqueHealth payload.
type MasqueHealthView struct {
	Settings  masquehealth.MasqueHealthSettings `json:"settings"`
	Outbounds []masquehealth.MasqueHealthStatus `json:"outbounds"`
}

func (a *XraySettingController) masqueHealthView() (MasqueHealthView, error) {
	settings, err := a.MasqueHealthService.GetSettings()
	if err != nil {
		return MasqueHealthView{}, err
	}
	return MasqueHealthView{Settings: settings, Outbounds: a.MasqueHealthService.Statuses()}, nil
}

// getMasqueHealth returns the health-check settings and the last probe result of every masque outbound.
func (a *XraySettingController) getMasqueHealth(c *gin.Context) {
	view, err := a.masqueHealthView()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.getSettings"), err)
		return
	}
	jsonObj(c, view, nil)
}

// saveMasqueHealth stores the settings and reloads the probe inbounds into a running core.
func (a *XraySettingController) saveMasqueHealth(c *gin.Context) {
	var in masquehealth.MasqueHealthSettings
	if err := c.ShouldBind(&in); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	if _, err := a.MasqueHealthService.SaveSettings(in); err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	if a.XrayService.IsXrayRunning() {
		if err := a.XrayService.RestartXray(false); err != nil {
			jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
			return
		}
	}
	view, err := a.masqueHealthView()
	if err != nil {
		jsonMsg(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), err)
		return
	}
	jsonMsgObj(c, I18nWeb(c, "pages.settings.toasts.modifySettings"), view, nil)
}
