package catalog

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/graysui/JMlab/internal/auth"
	"github.com/graysui/JMlab/internal/config"
	"github.com/graysui/JMlab/internal/module"
	"github.com/graysui/JMlab/internal/repository"
)

func TestAuditConciseSummariesForRankingsPlaybackAndModules(t *testing.T) {
	ctx := context.Background()
	db, err := repository.Open(ctx, "sqlite://"+filepath.ToSlash(filepath.Join(t.TempDir(), "audit.db")), "../../migrations", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	store := auth.NewStore(db)
	admin, err := store.CreateUser(ctx, "admin", "管理员", "unused", "Admin")
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.CreateSession(ctx, admin, "web", "dev-1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{MasterKey: strings.Repeat("test", 16)}
	a := auth.NewService(db, cfg, nil)
	c := NewService(db, a, nil)
	bus := module.NewEventBus(nil)
	c.SetEventBus(bus)

	// Record a task_succeeded with ranking item counts, a playback_start, playback_stop, playback_failed, and login.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.DB().ExecContext(ctx, db.Rebind(`INSERT INTO tasks(id,type,payload_json,status,progress,retry_count,max_retries,started_at,created_at,updated_at) VALUES ('task-1','generate_ranking','{}','running',50,0,1,?,?,?)`), now, now, now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.DB().ExecContext(ctx, db.Rebind(`INSERT INTO task_attempts(id,task_id,attempt_number,status,started_at) VALUES ('att-1','task-1',1,'running',?)`), now)
	if err != nil {
		t.Fatal(err)
	}
	c.succeedTaskWithMeta(ctx, taskRecord{ID: "task-1", Type: "generate_ranking", AttemptNumber: 1}, map[string]any{
		"moduleName":  "MissAV",
		"rankingName": "今日热门",
		"period":      "all",
		"periodLabel": "全部",
		"itemCount":   24,
		"created":     20,
		"updated":     4,
	})
	c.auditWithResult(ctx, admin.ID, "playback_start", "media_item", "item-1", "req-1", "success", map[string]any{
		"itemCode":        "ABC-123",
		"itemTitle":       "测试影片",
		"deviceName":      "Hills",
		"positionSeconds": 75,
		"durationSeconds": 3600,
		"playbackPercent": 2,
	})
	c.auditWithResult(ctx, admin.ID, "playback_stop", "media_item", "item-1", "req-2", "success", map[string]any{
		"itemCode":        "ABC-123",
		"itemTitle":       "测试影片",
		"deviceName":      "Hills",
		"positionSeconds": 3300,
		"durationSeconds": 3600,
		"playbackPercent": 92,
		"watched":         true,
	})
	c.auditWithResult(ctx, admin.ID, "playback_failed", "media_item", "item-1", "req-3", "failed", map[string]any{
		"itemCode":     "ABC-123",
		"itemTitle":    "测试影片",
		"stage":        "选源解析",
		"errorMessage": "上游返回 403",
	})
	c.auditWithResult(ctx, "", "module_status_changed", "module", "jav-missav", "", "failed", map[string]any{
		"moduleName": "MissAV",
		"status":     "error",
		"reason":     "来源连续连接失败",
	})

	router := chi.NewRouter()
	c.RegisterRoutes(router)
	req := httptest.NewRequest("GET", "/audit-logs?limit=20", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	router.ServeHTTP(res, req)
	if res.Code != 200 {
		t.Fatalf("GET /audit-logs failed: %d %s", res.Code, res.Body.String())
	}
	var body struct {
		Items []auditRecord `json:"items"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	joined := make([]string, 0, len(body.Items))
	for _, it := range body.Items {
		joined = append(joined, it.Summary)
	}
	all := strings.Join(joined, "\n")
	for _, want := range []string{
		"获取 24 部影片（新增 20、更新 4）",
		"开始播放「ABC-123 测试影片」",
		"已看完",
		"播放「ABC-123 测试影片」失败（选源解析）：上游返回 403",
		"模块「MissAV」状态变为运行异常：来源连续连接失败",
	} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing expected concise summary %q in:\n%s", want, all)
		}
	}
}
