// Copyright (c) 2025 LucX-UI Project.
// Licensed under the PolyForm Noncommercial License 1.0.0.
// LucX-UI Component. Free for personal and educational use.
// Commercial use (including VPN resale) requires explicit written permission from the author.
// SPDX-License-Identifier: PolyForm-Noncommercial-1.0.0

package job

import (
	"context"

	"github.com/mhsanaei/3x-ui/v3/internal/web/service"
)

// MasqueHealthJob ticks often; the service decides when a probe cycle is due.
type MasqueHealthJob struct {
	service service.MasqueHealthService
}

// NewMasqueHealthJob creates the job.
func NewMasqueHealthJob() *MasqueHealthJob { return &MasqueHealthJob{} }

// Run probes the masque outbounds of the running core when the configured interval has elapsed.
func (j *MasqueHealthJob) Run() {
	j.service.RunDueCycle(context.Background())
}
