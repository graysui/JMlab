package catalog

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/graysui/JMlab/internal/auth"
)

type auditRecord struct {
	ID            string   `json:"id"`
	ActorUserID   string   `json:"actorUserId,omitempty"`
	ActorUsername string   `json:"actorUsername,omitempty"`
	ActorName     string   `json:"actorName,omitempty"`
	Action        string   `json:"action"`
	ActionLabel   string   `json:"actionLabel"`
	ResourceType  string   `json:"resourceType"`
	ResourceLabel string   `json:"resourceLabel"`
	ResourceID    string   `json:"resourceId,omitempty"`
	RequestID     string   `json:"requestId,omitempty"`
	Result        string   `json:"result"`
	ResultLabel   string   `json:"resultLabel"`
	Summary       string   `json:"summary"`
	Details       []string `json:"details"`
	Metadata      any      `json:"metadata"`
	CreatedAt     string   `json:"createdAt"`
}

var auditActionLabels = map[string]string{
	"login":                          "登录系统",
	"logout":                         "退出登录",
	"update_preferences":             "修改个人偏好设置",
	"create_user":                    "创建用户账号",
	"update_user":                    "修改用户信息",
	"reset_password":                 "重置用户密码",
	"revoke_sessions":                "注销用户会话",
	"delete_user":                    "删除用户账号",
	"set_library_permissions":        "配置媒体库权限",
	"create_library":                 "创建媒体库",
	"update_library":                 "修改媒体库设置",
	"delete_library":                 "删除媒体库",
	"create_collection":              "创建合集",
	"import_collection":              "导入合集",
	"update_collection":              "修改合集",
	"delete_collection":              "删除合集",
	"add_collection_items":           "向合集添加作品",
	"update_collection_item":         "调整合集作品顺序",
	"delete_collection_item":         "从合集移除作品",
	"clear_collection":               "清空合集作品",
	"cleanup_collections":            "清理无效合集记录",
	"import_module_media":            "通过模块导入作品",
	"supplement_sync_items":          "批量补充同步作品",
	"update_item":                    "编辑作品信息",
	"sync_item":                      "发起作品同步",
	"lock_item_fields":               "锁定作品字段",
	"reload_images":                  "重新加载作品图片",
	"generate_module_ranking":        "发起模块榜单同步",
	"generate_ranking":               "发起榜单同步",
	"replace_ranking":                "更新榜单内容",
	"update_ranking_schedule":        "修改榜单定时计划",
	"update_module_ranking_schedule": "修改模块榜单定时计划",
	"trigger_all_rankings":           "触发全部榜单同步",
	"retry_task":                     "重新排队后台任务",
	"cancel_task":                    "取消后台任务",
	"task_succeeded":                 "后台任务执行完成",
	"task_failed":                    "后台任务执行失败",
	"inspect_module_package":         "读取并校验模块包",
	"install_module_package":         "安装或更新本地模块包",
	"install_module":                 "接入外部模块",
	"configure_module":               "保存模块配置",
	"update_module_manifest":         "更新外部模块清单",
	"uninstall_module":               "卸载模块",
	"reload_modules":                 "刷新模块运行状态",
	"invoke_module_action":           "执行模块管理操作",
	"module_status_changed":          "模块运行状态变化",
	"playback_start":                 "开始播放",
	"playback_stop":                  "停止播放",
	"playback_failed":                "播放失败",
	"update_playback_source":         "更新作品播放源",
	"enable_playback_source":         "启用作品播放源",
	"disable_playback_source":        "停用作品播放源",
	"delete_playback_source":         "删除作品播放源",
	"create_relation":                "新建关联实体",
	"update_relation":                "修改关联实体",
	"merge_relation":                 "合并关联实体",
	"update_relation_note":           "修改关联实体备注",
	"batch_exclude_relation":         "批量隐藏关联实体",
	"batch_include_relation":         "批量恢复关联实体",
	"create_backup_target":           "新增备份目标",
	"update_backup_target":           "修改备份目标",
	"delete_backup_target":           "删除备份目标",
	"test_backup_target":             "测试备份目标连通性",
	"backup_started":                 "启动系统备份",
	"backup_completed":               "完成系统备份",
	"import_json":                    "导入数据文件",
	"restore_backup":                 "恢复备份数据",
	"reset_database":                 "重置系统数据库",
}

var auditResourceLabels = map[string]string{
	"user":             "用户账号",
	"session":          "登录会话",
	"library":          "媒体库",
	"collection":       "合集",
	"media_item":       "媒体作品",
	"virtual_item":     "媒体作品",
	"module":           "扩展模块",
	"task":             "后台任务",
	"ranking":          "榜单",
	"ranking_schedule": "榜单定时计划",
	"playback_source":  "播放源",
	"backup_target":    "备份目标",
	"backup_run":       "备份任务",
	"database":         "系统数据库",
	"people":           "人物",
	"studios":          "片商",
	"series":           "系列",
	"tags":             "标签",
}

var auditResultLabels = map[string]string{
	"success":   "成功",
	"succeeded": "成功",
	"partial":   "部分成功",
	"failed":    "失败",
	"error":     "失败",
}

var auditMetadataKeyLabels = map[string]string{
	"name":               "名称",
	"moduleName":         "所属模块",
	"moduleId":           "模块标识",
	"version":            "版本号",
	"enabled":            "启用状态",
	"status":             "运行状态",
	"healthy":            "连通状态",
	"actionId":           "操作项",
	"actionName":         "操作名称",
	"message":            "返回说明",
	"rankingType":        "榜单标识",
	"rankingName":        "榜单名称",
	"period":             "榜单周期",
	"periodLabel":        "周期名称",
	"taskId":             "关联任务编号",
	"taskType":           "任务类型",
	"taskSummary":        "任务内容",
	"reused":             "是否复用排队任务",
	"retryCount":         "已重试次数",
	"errorCode":          "错误类别",
	"errorMessage":       "错误详情",
	"itemType":           "媒体类型",
	"itemId":             "作品编号",
	"title":              "作品标题",
	"isPublic":           "公开可见",
	"isAdult":            "成人内容",
	"count":              "涉及数量",
	"created":            "新增数量",
	"updated":            "更新数量",
	"removed":            "移除数量",
	"removedItems":       "清理条目数",
	"removedCollections": "清理合集数",
	"loaded":             "已加载模块数",
	"failed":             "失败数量",
	"succeeded":          "成功数量",
	"targetCount":        "目标数量",
	"updateTime":         "计划时间",
	"intervalHours":      "更新间隔（小时）",
	"changedFields":      "变更配置项",
	"clearedSecrets":     "已清除凭证项",
	"lockedFields":       "已锁定字段",
	"username":           "用户名",
	"displayName":        "显示名称",
	"roles":              "角色",
	"previousStatus":     "原状态",
	"reason":             "变化原因",
	"itemCount":          "获取影片数",
	"itemCode":           "影片番号",
	"itemTitle":          "影片标题",
	"deviceName":         "播放设备",
	"positionSeconds":    "播放位置（秒）",
	"durationSeconds":    "总时长（秒）",
	"playbackPercent":    "观看进度（%）",
	"playbackState":      "播放状态",
	"watched":            "是否已看",
	"stage":              "失败阶段",
	"sourceId":           "播放源",
	"clientName":         "客户端",
}

func (s *Service) listAuditLogs(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFromContext(r.Context())
	queryValues := r.URL.Query()
	limit := parseTaskLimit(queryValues.Get("limit"), 100, 200)
	offset := parseTaskOffset(queryValues.Get("offset"))
	where := make([]string, 0, 8)
	args := make([]any, 0, 10)
	if !isAdmin(principal.User) {
		where = append(where, "a.actor_user_id = ?")
		args = append(args, principal.User.ID)
	}
	for _, filter := range []struct {
		name  string
		field string
	}{
		{name: "action", field: "a.action"},
		{name: "resourceType", field: "a.resource_type"},
		{name: "resourceId", field: "a.resource_id"},
		{name: "actorUserId", field: "a.actor_user_id"},
		{name: "result", field: "a.result"},
	} {
		value := strings.TrimSpace(queryValues.Get(filter.name))
		if value == "" {
			continue
		}
		if len([]rune(value)) > 160 {
			writeError(w, r, http.StatusBadRequest, "INVALID_AUDIT_FILTER", "日志筛选条件过长")
			return
		}
		where = append(where, filter.field+" = ?")
		args = append(args, value)
	}
	if keyword := strings.TrimSpace(queryValues.Get("keyword")); keyword != "" {
		if len([]rune(keyword)) > 160 {
			writeError(w, r, http.StatusBadRequest, "INVALID_AUDIT_FILTER", "关键词筛选条件过长")
			return
		}
		pattern := "%" + keyword + "%"
		where = append(where, "(a.action LIKE ? OR a.resource_type LIKE ? OR COALESCE(a.resource_id, '') LIKE ? OR COALESCE(a.metadata_json, '') LIKE ? OR COALESCE(u.username, '') LIKE ? OR COALESCE(u.display_name, '') LIKE ?)")
		args = append(args, pattern, pattern, pattern, pattern, pattern, pattern)
	}
	for _, filter := range []struct {
		name  string
		field string
	}{
		{name: "from", field: "a.created_at >= ?"},
		{name: "to", field: "a.created_at <= ?"},
	} {
		value := strings.TrimSpace(queryValues.Get(filter.name))
		if value == "" {
			continue
		}
		if _, err := time.Parse(time.RFC3339, value); err != nil {
			writeError(w, r, http.StatusBadRequest, "INVALID_AUDIT_FILTER", "时间筛选条件必须是 RFC3339")
			return
		}
		where = append(where, filter.field)
		args = append(args, value)
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = " WHERE " + strings.Join(where, " AND ")
	}
	baseQuery := " FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_user_id"
	var total int
	if err := s.db.DB().QueryRowContext(r.Context(), s.db.Rebind("SELECT COUNT(*)"+baseQuery+whereSQL), args...).Scan(&total); err != nil {
		writeError(w, r, http.StatusInternalServerError, "AUDIT_LOGS_READ_FAILED", "读取运行日志失败")
		return
	}
	query := "SELECT a.id, COALESCE(a.actor_user_id, ''), COALESCE(u.username, ''), COALESCE(u.display_name, ''), a.action, a.resource_type, COALESCE(a.resource_id, ''), COALESCE(a.request_id, ''), a.result, COALESCE(a.metadata_json, '{}'), a.created_at" + baseQuery + whereSQL + " ORDER BY a.created_at DESC, a.id DESC LIMIT ? OFFSET ?"
	queryArgs := append(append([]any{}, args...), limit, offset)
	rows, err := s.db.DB().QueryContext(r.Context(), s.db.Rebind(query), queryArgs...)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "AUDIT_LOGS_READ_FAILED", "读取运行日志失败")
		return
	}
	items := make([]auditRecord, 0, limit)
	for rows.Next() {
		var item auditRecord
		var metadata string
		if err := rows.Scan(&item.ID, &item.ActorUserID, &item.ActorUsername, &item.ActorName, &item.Action, &item.ResourceType, &item.ResourceID, &item.RequestID, &item.Result, &metadata, &item.CreatedAt); err != nil {
			_ = rows.Close()
			writeError(w, r, http.StatusInternalServerError, "AUDIT_LOGS_READ_FAILED", "读取运行日志失败")
			return
		}
		item.Metadata = sanitizeAuditMetadata(metadata)
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		writeError(w, r, http.StatusInternalServerError, "AUDIT_LOGS_READ_FAILED", "读取运行日志失败")
		return
	}
	if err := rows.Close(); err != nil {
		writeError(w, r, http.StatusInternalServerError, "AUDIT_LOGS_READ_FAILED", "读取运行日志失败")
		return
	}
	for i := range items {
		s.enrichAuditRecord(r.Context(), &items[i])
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total, "limit": limit, "offset": offset})
}

func (s *Service) enrichAuditRecord(ctx context.Context, item *auditRecord) {
	item.ActionLabel = auditActionLabel(item.Action)
	item.ResourceLabel = auditResourceLabel(item.ResourceType)
	item.ResultLabel = auditResultLabel(item.Result)

	actor := strings.TrimSpace(item.ActorName)
	if actor == "" {
		actor = strings.TrimSpace(item.ActorUsername)
	}
	if actor == "" {
		if item.ActorUserID != "" {
			actor = "用户 " + item.ActorUserID
		} else {
			actor = "系统后台"
		}
	}

	metaMap, _ := item.Metadata.(map[string]any)
	targetName := s.resolveAuditTargetName(ctx, item.ResourceType, item.ResourceID, metaMap)
	item.Summary = buildConciseAuditSummary(item, actor, targetName, metaMap)

	details := make([]string, 0, 8)
	details = append(details, fmt.Sprintf("执行主体：%s", actor))
	if targetName != "" && item.ResourceID != "" && targetName != item.ResourceID {
		details = append(details, fmt.Sprintf("涉及对象：%s「%s」（编号：%s）", item.ResourceLabel, targetName, item.ResourceID))
	} else if item.ResourceID != "" {
		details = append(details, fmt.Sprintf("涉及对象：%s（编号：%s）", item.ResourceLabel, item.ResourceID))
	} else {
		details = append(details, fmt.Sprintf("涉及对象：%s", item.ResourceLabel))
	}
	details = append(details, fmt.Sprintf("执行结果：%s", item.ResultLabel))

	if len(metaMap) > 0 {
		keys := make([]string, 0, len(metaMap))
		for k := range metaMap {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, key := range keys {
			rendered := formatAuditMetaValue(key, metaMap[key])
			if rendered == "" {
				continue
			}
			label := auditMetadataKeyLabels[key]
			if label == "" {
				label = key
			}
			details = append(details, fmt.Sprintf("%s：%s", label, rendered))
		}
	}

	if item.RequestID != "" {
		details = append(details, fmt.Sprintf("请求追踪号：%s", item.RequestID))
	}
	item.Details = details
}

func buildConciseAuditSummary(item *auditRecord, actor, targetName string, meta map[string]any) string {
	errMsg := compactLogText(metaString(meta, "errorMessage"), 140)
	failed := item.Result == "failed" || item.Result == "error"

	switch item.Action {
	case "login":
		username := metaString(meta, "username")
		if username == "" {
			username = actor
		}
		if failed {
			if errMsg != "" {
				return fmt.Sprintf("账号「%s」登录失败：%s", username, errMsg)
			}
			return fmt.Sprintf("账号「%s」登录失败", username)
		}
		if client := metaString(meta, "clientName"); client != "" {
			return fmt.Sprintf("%s 登录系统（%s）", actor, client)
		}
		return fmt.Sprintf("%s 登录系统", actor)
	case "logout":
		return fmt.Sprintf("%s 退出登录", actor)
	case "generate_module_ranking":
		desc := formatRankingTarget(meta, targetName)
		if metaBool(meta, "reused") {
			return fmt.Sprintf("%s 发起同步榜单「%s」（复用已有排队任务）", actor, desc)
		}
		return fmt.Sprintf("%s 发起同步榜单「%s」", actor, desc)
	case "task_succeeded":
		if total, ok := metaInt(meta, "itemCount"); ok {
			desc := formatRankingTarget(meta, metaString(meta, "taskSummary"))
			created, _ := metaInt(meta, "created")
			updated, _ := metaInt(meta, "updated")
			return fmt.Sprintf("榜单同步完成「%s」：获取 %d 部影片（新增 %d、更新 %d）", desc, total, created, updated)
		}
		if taskSummary := metaString(meta, "taskSummary"); taskSummary != "" {
			return fmt.Sprintf("后台任务完成「%s」", taskSummary)
		}
		return "后台任务执行完成"
	case "task_failed":
		taskSummary := metaString(meta, "taskSummary")
		if taskSummary == "" {
			taskSummary = targetName
		}
		if errMsg != "" {
			return fmt.Sprintf("后台任务失败「%s」：%s", taskSummary, errMsg)
		}
		return fmt.Sprintf("后台任务失败「%s」", taskSummary)
	case "playback_start":
		mediaLabel := formatMediaLabel(meta, targetName)
		device := metaString(meta, "deviceName")
		pos, _ := metaInt(meta, "positionSeconds")
		dur, _ := metaInt(meta, "durationSeconds")
		pct, hasPct := metaInt(meta, "playbackPercent")
		var parts []string
		if pos > 0 || dur > 0 {
			if dur > 0 {
				parts = append(parts, fmt.Sprintf("%s / %s", formatSecondsCompact(pos), formatSecondsCompact(dur)))
			} else {
				parts = append(parts, formatSecondsCompact(pos))
			}
		}
		if hasPct && dur > 0 {
			parts = append(parts, fmt.Sprintf("%d%%", pct))
		}
		deviceText := ""
		if device != "" {
			deviceText = fmt.Sprintf("在 %s ", device)
		}
		if len(parts) > 0 {
			return fmt.Sprintf("%s %s开始播放「%s」（%s）", actor, deviceText, mediaLabel, strings.Join(parts, "，"))
		}
		return fmt.Sprintf("%s %s开始播放「%s」", actor, deviceText, mediaLabel)
	case "playback_stop":
		mediaLabel := formatMediaLabel(meta, targetName)
		device := metaString(meta, "deviceName")
		pos, _ := metaInt(meta, "positionSeconds")
		dur, _ := metaInt(meta, "durationSeconds")
		pct, hasPct := metaInt(meta, "playbackPercent")
		var parts []string
		if dur > 0 {
			parts = append(parts, fmt.Sprintf("%s / %s", formatSecondsCompact(pos), formatSecondsCompact(dur)))
		} else if pos > 0 {
			parts = append(parts, formatSecondsCompact(pos))
		}
		if hasPct && dur > 0 {
			parts = append(parts, fmt.Sprintf("%d%%", pct))
		}
		if metaBool(meta, "watched") {
			parts = append(parts, "已看完")
		}
		deviceText := ""
		if device != "" {
			deviceText = fmt.Sprintf("在 %s ", device)
		}
		if len(parts) > 0 {
			return fmt.Sprintf("%s %s停止播放「%s」（%s）", actor, deviceText, mediaLabel, strings.Join(parts, "，"))
		}
		return fmt.Sprintf("%s %s停止播放「%s」", actor, deviceText, mediaLabel)
	case "playback_failed":
		mediaLabel := formatMediaLabel(meta, targetName)
		stage := metaString(meta, "stage")
		prefix := actor
		if prefix == "" {
			prefix = "系统"
		}
		if stage != "" && errMsg != "" {
			return fmt.Sprintf("%s 播放「%s」失败（%s）：%s", prefix, mediaLabel, stage, errMsg)
		}
		if errMsg != "" {
			return fmt.Sprintf("%s 播放「%s」失败：%s", prefix, mediaLabel, errMsg)
		}
		return fmt.Sprintf("%s 播放「%s」失败", prefix, mediaLabel)
	case "module_status_changed":
		modName := metaString(meta, "moduleName")
		if modName == "" {
			modName = targetName
		}
		statusLabel := generalStatusLabel(metaString(meta, "status"))
		reason := compactLogText(metaString(meta, "reason"), 120)
		if reason != "" {
			return fmt.Sprintf("模块「%s」状态变为%s：%s", modName, statusLabel, reason)
		}
		return fmt.Sprintf("模块「%s」状态变为%s", modName, statusLabel)
	case "invoke_module_action":
		msg := compactLogText(metaString(meta, "message"), 120)
		if msg != "" {
			return fmt.Sprintf("%s 执行模块「%s」：%s", actor, targetName, msg)
		}
		return fmt.Sprintf("%s 执行模块「%s」", actor, targetName)
	case "configure_module":
		statusText := ""
		if enabled, ok := meta["enabled"].(bool); ok {
			if enabled {
				statusText = "已启用"
			} else {
				statusText = "已停用"
			}
		}
		if statusText != "" {
			return fmt.Sprintf("%s 保存模块「%s」配置（%s）", actor, targetName, statusText)
		}
		return fmt.Sprintf("%s 保存模块「%s」配置", actor, targetName)
	case "install_module_package", "install_module":
		ver := metaString(meta, "version")
		if ver != "" {
			return fmt.Sprintf("%s %s「%s」（v%s）", actor, item.ActionLabel, targetName, ver)
		}
		return fmt.Sprintf("%s %s「%s」", actor, item.ActionLabel, targetName)
	}

	base := fmt.Sprintf("%s %s", actor, item.ActionLabel)
	if targetName != "" {
		base += fmt.Sprintf("「%s」", targetName)
	}
	if errMsg != "" {
		return base + " 失败：" + errMsg
	}
	if failed {
		return base + " 失败"
	}
	if msg := compactLogText(metaString(meta, "message"), 100); msg != "" {
		return base + "：" + msg
	}
	return base
}

func formatRankingTarget(meta map[string]any, fallback string) string {
	modName := metaString(meta, "moduleName")
	rankName := metaString(meta, "rankingName")
	periodLabel := metaString(meta, "periodLabel")
	if periodLabel == "" {
		periodLabel = rankingPeriodLabel(metaString(meta, "period"))
	}
	if modName != "" && rankName != "" {
		if periodLabel != "" {
			return fmt.Sprintf("%s · %s（%s）", modName, rankName, periodLabel)
		}
		return fmt.Sprintf("%s · %s", modName, rankName)
	}
	if strings.TrimSpace(fallback) != "" {
		return strings.TrimSpace(fallback)
	}
	return "未知榜单"
}

func formatMediaLabel(meta map[string]any, fallback string) string {
	code := metaString(meta, "itemCode")
	title := metaString(meta, "itemTitle")
	if code != "" && title != "" {
		if strings.HasPrefix(strings.ToUpper(title), strings.ToUpper(code)) {
			return compactLogText(title, 60)
		}
		return compactLogText(code+" "+title, 60)
	}
	if title != "" {
		return compactLogText(title, 60)
	}
	if code != "" {
		return code
	}
	return fallback
}

func metaString(meta map[string]any, keys ...string) string {
	for _, key := range keys {
		if meta == nil {
			continue
		}
		if raw, ok := meta[key].(string); ok && strings.TrimSpace(raw) != "" {
			return strings.TrimSpace(raw)
		}
	}
	return ""
}

func metaInt(meta map[string]any, keys ...string) (int64, bool) {
	for _, key := range keys {
		if meta == nil {
			continue
		}
		switch val := meta[key].(type) {
		case float64:
			return int64(val), true
		case int64:
			return val, true
		case int:
			return int64(val), true
		}
	}
	return 0, false
}

func metaBool(meta map[string]any, key string) bool {
	if meta == nil {
		return false
	}
	val, _ := meta[key].(bool)
	return val
}

func formatSecondsCompact(sec int64) string {
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func compactLogText(value string, maxRunes int) string {
	cleaned := strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
	if maxRunes <= 0 {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return string(runes[:maxRunes]) + "…"
}

func (s *Service) resolveAuditTargetName(ctx context.Context, resourceType, resourceID string, meta map[string]any) string {
	for _, key := range []string{"taskSummary", "name", "title", "moduleName", "displayName", "username"} {
		if raw, ok := meta[key].(string); ok && strings.TrimSpace(raw) != "" {
			return strings.TrimSpace(raw)
		}
	}
	if resourceID == "" {
		return ""
	}
	switch resourceType {
	case "library":
		var name string
		if err := s.db.DB().QueryRowContext(ctx, s.db.Rebind("SELECT name FROM virtual_libraries WHERE id = ?"), resourceID).Scan(&name); err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	case "module":
		modID := resourceID
		actionSuffix := ""
		if idx := strings.Index(resourceID, ":"); idx > 0 {
			modID = resourceID[:idx]
			actionSuffix = resourceID[idx+1:]
		}
		if s.modules != nil {
			if entry, ok := s.modules.Get(modID); ok && entry.Manifest != nil && strings.TrimSpace(entry.Manifest.Name) != "" {
				if actionSuffix != "" {
					for _, act := range entry.Manifest.Actions {
						if act.ID == actionSuffix && strings.TrimSpace(act.Name) != "" {
							return entry.Manifest.Name + " · " + act.Name
						}
					}
					return entry.Manifest.Name + " · " + actionSuffix
				}
				return entry.Manifest.Name
			}
		}
		if modID == "all" {
			return "全部模块"
		}
	case "task":
		var taskType, payloadJSON string
		if err := s.db.DB().QueryRowContext(ctx, s.db.Rebind("SELECT type, COALESCE(payload_json, '{}') FROM tasks WHERE id = ?"), resourceID).Scan(&taskType, &payloadJSON); err == nil {
			if summary := s.describeTaskPayload(ctx, taskType, payloadJSON); summary != "" {
				return summary
			}
			return taskTypeLabel(taskType)
		}
	case "media_item", "virtual_item":
		var title, code string
		if err := s.db.DB().QueryRowContext(ctx, s.db.Rebind("SELECT COALESCE(title, ''), COALESCE(code, '') FROM media_items WHERE id = ?"), resourceID).Scan(&title, &code); err == nil {
			if strings.TrimSpace(code) != "" && strings.TrimSpace(title) != "" {
				return strings.TrimSpace(code) + " " + strings.TrimSpace(title)
			}
			if strings.TrimSpace(title) != "" {
				return strings.TrimSpace(title)
			}
		}
	case "collection":
		var name string
		if err := s.db.DB().QueryRowContext(ctx, s.db.Rebind("SELECT name FROM collections WHERE id = ?"), resourceID).Scan(&name); err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	case "user":
		var username, displayName string
		if err := s.db.DB().QueryRowContext(ctx, s.db.Rebind("SELECT COALESCE(username, ''), COALESCE(display_name, '') FROM users WHERE id = ?"), resourceID).Scan(&username, &displayName); err == nil {
			if strings.TrimSpace(displayName) != "" {
				return strings.TrimSpace(displayName)
			}
			if strings.TrimSpace(username) != "" {
				return strings.TrimSpace(username)
			}
		}
	}
	return resourceID
}

func auditActionLabel(action string) string {
	if label, ok := auditActionLabels[action]; ok {
		return label
	}
	return action
}

func auditResourceLabel(resourceType string) string {
	if label, ok := auditResourceLabels[resourceType]; ok {
		return label
	}
	return resourceType
}

func auditResultLabel(result string) string {
	if label, ok := auditResultLabels[strings.ToLower(strings.TrimSpace(result))]; ok {
		return label
	}
	return result
}

func formatAuditMetaValue(key string, value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case bool:
		if key == "enabled" {
			if typed {
				return "已启用"
			}
			return "已停用"
		}
		if key == "healthy" {
			if typed {
				return "连接正常"
			}
			return "连接异常"
		}
		if typed {
			return "是"
		}
		return "否"
	case float64:
		if typed == float64(int64(typed)) {
			return fmt.Sprintf("%d", int64(typed))
		}
		return fmt.Sprintf("%.2f", typed)
	case string:
		v := strings.TrimSpace(typed)
		if v == "" {
			return ""
		}
		switch key {
		case "taskType":
			return taskTypeLabel(v)
		case "errorCode":
			return taskErrorCodeLabel(v)
		case "period":
			return rankingPeriodLabel(v)
		case "itemType":
			return mediaItemTypeLabel(v)
		case "status", "previousStatus":
			return generalStatusLabel(v)
		default:
			return v
		}
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := formatAuditMetaValue("", item); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "、")
	case map[string]any:
		if len(typed) == 0 {
			return ""
		}
		encoded, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(encoded)
	default:
		return fmt.Sprint(typed)
	}
}

func mediaItemTypeLabel(itemType string) string {
	switch strings.ToLower(strings.TrimSpace(itemType)) {
	case "movie":
		return "电影"
	case "series":
		return "剧集"
	case "season":
		return "季"
	case "episode":
		return "单集"
	case "video":
		return "视频"
	case "collection":
		return "合集"
	case "people":
		return "人物"
	case "mixed":
		return "混合"
	default:
		return itemType
	}
}

func rankingPeriodLabel(period string) string {
	switch strings.ToLower(strings.TrimSpace(period)) {
	case "daily":
		return "日榜"
	case "weekly":
		return "周榜"
	case "monthly":
		return "月榜"
	case "all":
		return "总榜"
	default:
		return period
	}
}

func generalStatusLabel(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "active":
		return "正常运行"
	case "disabled":
		return "已停用"
	case "error":
		return "运行异常"
	case "loading":
		return "启动中"
	case "queued":
		return "排队中"
	case "running":
		return "运行中"
	case "retrying":
		return "等待重试"
	case "succeeded", "success":
		return "成功"
	case "partial":
		return "部分成功"
	case "failed":
		return "失败"
	case "cancelled":
		return "已取消"
	default:
		return status
	}
}

func taskTypeLabel(taskType string) string {
	switch taskType {
	case "sync_item":
		return "同步作品信息"
	case "generate_ranking":
		return "同步模块榜单"
	case "backup":
		return "系统备份"
	default:
		return taskType
	}
}

func taskErrorCodeLabel(code string) string {
	switch code {
	case "MODULE_UNAVAILABLE":
		return "模块不可用"
	case "RANKING_FETCH_FAILED":
		return "榜单获取失败"
	case "INVALID_RANKING":
		return "榜单配置无效"
	case "INVALID_RANKING_SOURCE":
		return "榜单数据异常"
	case "NO_VALID_ITEMS":
		return "无有效内容"
	case "SOURCE_FETCH_FAILED":
		return "来源详情获取失败"
	case "MODULE_CHANGED":
		return "模块配置已变更"
	case "CATALOG_UPDATE_FAILED":
		return "媒体目录更新失败"
	case "RANKING_SAVE_FAILED":
		return "榜单保存失败"
	case "LIBRARY_MEMBERSHIP_FAILED":
		return "媒体库范围更新失败"
	case "UNSUPPORTED_TASK":
		return "不支持的任务类型"
	case "INVALID_TASK_PAYLOAD":
		return "任务参数无效"
	case "ITEM_NOT_FOUND":
		return "作品不存在"
	case "ADAPTER_UNAVAILABLE":
		return "信息来源未配置"
	case "BACKUP_FAILED":
		return "备份失败"
	case "BACKUP_PARTIAL":
		return "备份部分完成"
	case "BACKUP_TARGET_FAILED":
		return "备份目标写入失败"
	default:
		return code
	}
}

func (s *Service) describeTaskPayload(ctx context.Context, taskType, payloadJSON string) string {
	switch taskType {
	case "generate_ranking":
		var p moduleRankingPayload
		if json.Unmarshal([]byte(payloadJSON), &p) == nil && p.ModuleID != "" {
			modName := p.ModuleID
			rankName := p.RankingType
			periodName := rankingPeriodLabel(p.Period)
			if s.modules != nil {
				if entry, ok := s.modules.Get(p.ModuleID); ok && entry.Manifest != nil {
					if strings.TrimSpace(entry.Manifest.Name) != "" {
						modName = entry.Manifest.Name
					}
					for _, def := range entry.Manifest.RankingDefinitions() {
						if def.ID == p.RankingType {
							if strings.TrimSpace(def.Name) != "" {
								rankName = def.Name
							}
							for _, per := range def.Periods {
								if per.Value == p.Period && strings.TrimSpace(per.Label) != "" {
									periodName = per.Label
								}
							}
						}
					}
				}
			}
			if periodName != "" {
				return fmt.Sprintf("%s · %s（%s）", modName, rankName, periodName)
			}
			return fmt.Sprintf("%s · %s", modName, rankName)
		}
		var legacy struct {
			RankingType string `json:"rankingType"`
			Period      string `json:"period"`
		}
		if json.Unmarshal([]byte(payloadJSON), &legacy) == nil && legacy.RankingType != "" {
			return fmt.Sprintf("榜单 %s（%s）", legacy.RankingType, rankingPeriodLabel(legacy.Period))
		}
	case "sync_item":
		var p struct {
			ItemID string `json:"itemId"`
		}
		if json.Unmarshal([]byte(payloadJSON), &p) == nil && p.ItemID != "" {
			var title, code string
			if err := s.db.DB().QueryRowContext(ctx, s.db.Rebind("SELECT COALESCE(title, ''), COALESCE(code, '') FROM media_items WHERE id = ?"), p.ItemID).Scan(&title, &code); err == nil {
				if strings.TrimSpace(code) != "" && strings.TrimSpace(title) != "" {
					return fmt.Sprintf("作品「%s %s」", strings.TrimSpace(code), strings.TrimSpace(title))
				}
				if strings.TrimSpace(title) != "" {
					return fmt.Sprintf("作品「%s」", strings.TrimSpace(title))
				}
			}
			return "作品 " + p.ItemID
		}
	case "backup":
		var p struct {
			TargetIDs []string `json:"targetIds"`
		}
		if json.Unmarshal([]byte(payloadJSON), &p) == nil && len(p.TargetIDs) > 0 {
			return fmt.Sprintf("备份至 %d 个目标位置", len(p.TargetIDs))
		}
		return "系统数据备份"
	}
	return ""
}

func (s *Service) auditWithResult(ctx context.Context, actor, action, resource, resourceID, requestID, result string, meta map[string]any) {
	encoded := "{}"
	if len(meta) > 0 {
		if raw, err := json.Marshal(meta); err == nil {
			encoded = string(raw)
		}
	}
	if result == "" {
		result = "success"
	}
	var actorParam any
	if strings.TrimSpace(actor) != "" {
		actorParam = actor
	}
	_, _ = s.db.DB().ExecContext(ctx, s.db.Rebind("INSERT INTO audit_logs (id, actor_user_id, action, resource_type, resource_id, request_id, result, metadata_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)"), newID("aud"), actorParam, action, resource, resourceID, requestID, result, encoded, time.Now().UTC().Format(time.RFC3339Nano))
}

func sanitizeAuditMetadata(raw string) any {
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return map[string]any{}
	}
	return sanitizeAuditValue(value)
}

func sanitizeAuditValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(typed))
		for key, child := range typed {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "password") || strings.Contains(lower, "passwd") || strings.Contains(lower, "token") || strings.Contains(lower, "cookie") || strings.Contains(lower, "authorization") || strings.Contains(lower, "secret") || strings.Contains(lower, "credential") || lower == "key" || strings.HasSuffix(lower, "_key") || strings.HasSuffix(lower, "apikey") || strings.HasSuffix(lower, "privatekey") || strings.HasSuffix(lower, "accesskey") {
				result[key] = "[已隐藏]"
				continue
			}
			result[key] = sanitizeAuditValue(child)
		}
		return result
	case []any:
		result := make([]any, len(typed))
		for index, child := range typed {
			result[index] = sanitizeAuditValue(child)
		}
		return result
	case string:
		return redactTaskText(typed)
	default:
		return value
	}
}
