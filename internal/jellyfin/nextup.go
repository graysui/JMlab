package jellyfin

import (
	"net/http"
	"strings"

	"github.com/graysui/JMlab/internal/auth"
)

// nextUp returns the first unplayed episode of each started, visible series.
// An empty account/library is a valid empty result, including on first login.
func (s *Service) nextUp(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	values := r.URL.Query()
	if userID := firstValue(values, "UserId", "userId"); userID != "" && userID != p.User.ID {
		writeJellyfinError(w, http.StatusForbidden, "不能读取其他用户的待播剧集")
		return
	}
	conditions := []string{"episode.item_type='episode'", "season.item_type='season'", "series.item_type='series'", "COALESCE(state.is_watched,0)=0", "COALESCE(season.index_number,0)>0"}
	args := []any{p.User.ID, p.User.ID}
	for _, alias := range []string{"episode", "season", "series"} {
		visible, accessArgs := auth.MediaVisibilitySQL(alias, p.User.ID, auth.Elevated(p.User), false)
		conditions = append(conditions, "("+visible+")")
		args = append(args, accessArgs...)
	}
	if seriesID := firstValue(values, "SeriesId", "seriesId"); seriesID != "" {
		conditions = append(conditions, "series.id=?")
		args = append(args, seriesID)
	}
	if libraryID := firstValue(values, "ParentId", "parentId"); libraryID != "" {
		visible, accessArgs := auth.LibraryVisibilitySQL("library", p.User.ID, auth.Elevated(p.User), false)
		conditions = append(conditions, "EXISTS (SELECT 1 FROM library_items member JOIN virtual_libraries library ON library.id=member.library_id WHERE member.item_id=episode.id AND library.id=? AND ("+visible+"))")
		args = append(args, libraryID)
		args = append(args, accessArgs...)
	}
	visible, accessArgs := auth.MediaVisibilitySQL("played", p.User.ID, auth.Elevated(p.User), false)
	conditions = append(conditions, "EXISTS (SELECT 1 FROM media_items played JOIN media_items played_season ON played_season.id=played.parent_id JOIN user_item_states history ON history.item_id=played.id AND history.user_id=? WHERE played_season.parent_id=series.id AND (history.is_watched=1 OR history.playback_position_ticks>0) AND ("+visible+"))")
	args = append(args, p.User.ID)
	args = append(args, accessArgs...)
	query := `SELECT episode.id, ROW_NUMBER() OVER (PARTITION BY series.id ORDER BY season.index_number,episode.index_number,episode.id) AS position,
(SELECT MAX(history.last_played_at) FROM user_item_states history JOIN media_items played ON played.id=history.item_id JOIN media_items played_season ON played_season.id=played.parent_id WHERE history.user_id=? AND played_season.parent_id=series.id) AS last_played
FROM media_items episode JOIN media_items season ON season.id=episode.parent_id JOIN media_items series ON series.id=season.parent_id
LEFT JOIN user_item_states state ON state.item_id=episode.id AND state.user_id=? WHERE ` + strings.Join(conditions, " AND ")
	filtered := "SELECT id,last_played FROM (" + query + ") upcoming WHERE position=1"
	var total int
	if err := s.db.DB().QueryRowContext(r.Context(), s.db.Rebind("SELECT COUNT(*) FROM ("+filtered+") visible_next"), args...).Scan(&total); err != nil {
		writeJellyfinError(w, http.StatusInternalServerError, "统计待播剧集失败")
		return
	}
	start := parseNonNegative(firstValue(values, "StartIndex", "startIndex"), 0)
	limit := parseNonNegative(firstValue(values, "Limit", "limit"), 100)
	if limit == 0 || limit > 500 {
		limit = 100
	}
	ids, err := s.queryItemIDs(r.Context(), "SELECT id FROM ("+filtered+") next_items ORDER BY last_played DESC NULLS LAST,id LIMIT ? OFFSET ?", append(args, limit, start))
	if err != nil {
		writeJellyfinError(w, http.StatusInternalServerError, "读取待播剧集失败")
		return
	}
	items, err := s.batchBaseItems(r.Context(), ids, p.User.ID)
	if err != nil {
		writeJellyfinError(w, http.StatusInternalServerError, "读取待播剧集详情失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"Items": items, "TotalRecordCount": total, "StartIndex": start})
}
