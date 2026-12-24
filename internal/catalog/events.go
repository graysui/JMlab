package catalog

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/graysui/JMlab/internal/module"
)

// Configure before serving requests. Events contain stable IDs only, never
// source credentials, signed media addresses, or personal notes.
func (s *Service) SetEventBus(events *module.EventBus) {
	s.events = events
	if events != nil {
		lastStatus := map[string]string{}
		events.SubscribeNamed("catalog:library-memberships", []string{"module.status.changed"}, func(ctx context.Context, event module.Event) error {
			s.recordModuleStatusEvent(ctx, lastStatus, event)
			return s.SyncLibraryMemberships(ctx, "", "")
		})
	}
}

func (s *Service) recordModuleStatusEvent(ctx context.Context, lastStatus map[string]string, event module.Event) {
	var payload struct {
		ModuleID string `json:"moduleId"`
		Status   string `json:"status"`
	}
	if json.Unmarshal([]byte(event.PayloadJSON), &payload) != nil || strings.TrimSpace(payload.ModuleID) == "" {
		return
	}
	prev := lastStatus[payload.ModuleID]
	lastStatus[payload.ModuleID] = payload.Status
	shouldLog := payload.Status == "error" || payload.Status == "stopped" || (payload.Status == "active" && (prev == "error" || prev == "stopped"))
	if !shouldLog {
		return
	}
	moduleName := payload.ModuleID
	reason := ""
	if s.modules != nil {
		if entry, ok := s.modules.Get(payload.ModuleID); ok {
			if entry.Manifest != nil && strings.TrimSpace(entry.Manifest.Name) != "" {
				moduleName = entry.Manifest.Name
			}
			if reason = strings.TrimSpace(entry.LastError); reason == "" && payload.Status == "error" {
				reason = "模块健康检查连续失败"
			}
		}
	}
	result := "success"
	if payload.Status == "error" {
		result = "failed"
	}
	s.auditWithResult(ctx, "", "module_status_changed", "module", payload.ModuleID, "", result, map[string]any{
		"moduleId":       payload.ModuleID,
		"moduleName":     moduleName,
		"status":         payload.Status,
		"previousStatus": prev,
		"reason":         reason,
	})
}
func (s *Service) emitMedia(ctx context.Context, itemID string, created bool) {
	if s.events == nil {
		return
	}
	topic := "media.item.updated"
	if created {
		topic = "media.item.created"
	}
	s.events.Emit(ctx, topic, "", map[string]string{"itemId": itemID})
}
