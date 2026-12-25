package apiserver

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

const eventCataloguePageSize = 15

type eventCatalogueFace interface {
	QueryEventPage(context.Context, opslog.EventPageQuery) ([]opslog.EventPageRow, bool, error)
}

func eventCursorKey(row opslog.EventPageRow) string {
	p := row.Position
	return fmt.Sprintf("%d/%s/%d", p.Rank, p.Time.UTC().Format(time.RFC3339Nano), p.Row)
}

func eventCursorPosition(key string) (opslog.EventPosition, error) {
	if key == "" {
		return opslog.EventPosition{}, nil
	}
	parts := strings.Split(key, "/")
	if len(parts) == 3 {
		rank, rankErr := strconv.Atoi(parts[0])
		ts, timeErr := time.Parse(time.RFC3339Nano, parts[1])
		row, rowErr := strconv.ParseInt(parts[2], 10, 64)
		if rankErr == nil && (rank == 0 || rank == 1) && timeErr == nil && rowErr == nil && row > 0 {
			return opslog.EventPosition{Rank: rank, Time: ts, Row: row}, nil
		}
	}
	return opslog.EventPosition{}, fmt.Errorf("无效的事件分页游标")
}

func (d *deps) serveEventCatalogue(w http.ResponseWriter, r *http.Request, log EventLogFace, sch *scheme.Scheme, query opslog.EventQuery) {
	pager, ok := log.(eventCatalogueFace)
	if !ok {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "事件归档分页暂不可用"})
		return
	}
	params := r.URL.Query()
	// The catalogue has a fixed page size. The legacy view keeps its limit
	// semantics for callers that consume event windows.
	params.Set("limit", strconv.Itoa(eventCataloguePageSize))
	page, err := pagination.Parse(params, "event-catalogue")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	after, err := eventCursorPosition(page.After)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	sort := params.Get("sort")
	switch sort {
	case "", "level":
		sort = "level"
	case "time-asc", "time-desc":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "无效的事件排序"})
		return
	}
	query.Limit = page.Limit
	rows, more, err := pager.QueryEventPage(r.Context(), opslog.EventPageQuery{
		Match:      d.activityOwner(r.Context(), params.Get("system")),
		EventQuery: query, Sort: sort, After: after, Source: params.Get("source"), Scope: params.Get("scope"),
		Object: params.Get("object"), Search: strings.TrimSpace(params.Get("q")),
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_, next, more := pagination.Finish(rows, page, more, eventCursorKey)
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, eventRowOf(sch, row.EventLog))
	}
	response := map[string]any{"count": len(items), "events": items}
	page.Add(response, items, next, more)
	writeJSON(w, http.StatusOK, response)
}
