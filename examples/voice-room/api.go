package main

import (
	"context"
	"errors"
	"net/http"
	"regexp"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/plugins/matching"
	"github.com/liangyt123/stepharbor/plugins/retrieval"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/rank"
)

var validID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)

func (a *application) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /rooms", func(w http.ResponseWriter, r *http.Request) {
		rooms, err := a.recommend(r.Context(), r.URL.Query().Get("speaker"))
		reply(w, http.StatusOK, rooms, err)
	})
	mux.HandleFunc("POST /matches", func(w http.ResponseWriter, r *http.Request) {
		var input startRequest
		if status, err := httpkit.DecodeJSON(w, r, 4096, &input); err != nil {
			httpkit.WriteJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		if !validID.MatchString(input.ID) || !validID.MatchString(input.Room) || !validID.MatchString(input.Speaker) {
			httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "valid id, room, and speaker are required"})
			return
		}
		value, err := a.start(r.Context(), input)
		reply(w, http.StatusAccepted, value, err)
	})
	mux.HandleFunc("GET /sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		var value session
		err := a.db.WithContext(r.Context()).First(&value, "id = ?", r.PathValue("id")).Error
		reply(w, http.StatusOK, value, err)
	})
	mux.HandleFunc("POST /sessions/{id}/join", a.sessionAction(a.join))
	mux.HandleFunc("POST /sessions/{id}/cancel", a.sessionAction(a.cancel))
	mux.HandleFunc("POST /sessions/{id}/leave", a.sessionAction(a.leave))
	mux.HandleFunc("GET /speakers/{id}/points", func(w http.ResponseWriter, r *http.Request) {
		var points []award
		err := a.db.WithContext(r.Context()).Where("speaker_id = ?", r.PathValue("id")).Find(&points).Error
		total := 0
		for _, item := range points {
			total += item.Points
		}
		reply(w, http.StatusOK, map[string]int{"points": total}, err)
	})
	mux.HandleFunc("GET /workflow", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(a.plan.MermaidHTML())
	})
	return mux
}

func (a *application) sessionAction(action func(context.Context, string, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Speaker string `json:"speaker"`
		}
		if status, err := httpkit.DecodeJSON(w, r, 4096, &input); err != nil {
			httpkit.WriteJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		err := action(r.Context(), r.PathValue("id"), input.Speaker)
		reply(w, http.StatusAccepted, map[string]bool{"accepted": true}, err)
	}
}

func reply(w http.ResponseWriter, status int, value any, err error) {
	if err == nil {
		httpkit.WriteJSON(w, status, value)
		return
	}
	message := err.Error()
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		status, message = http.StatusNotFound, "room, speaker, or session not found"
	case errors.Is(err, errWrongUser):
		status = http.StatusForbidden
	case errors.Is(err, errConflict), errors.Is(err, errUnavailable),
		errors.Is(err, gormqueue.ErrEventLate), errors.Is(err, gormqueue.ErrEventClosed):
		status = http.StatusConflict
	default:
		status, message = http.StatusInternalServerError, "could not complete request"
	}
	httpkit.WriteJSON(w, status, map[string]string{"error": message})
}

func (a *application) recommend(ctx context.Context, speakerID string) ([]room, error) {
	var requester speaker
	if err := a.db.WithContext(ctx).First(&requester, "id = ?", speakerID).Error; err != nil {
		return nil, err
	}
	var rooms []room
	if err := a.db.WithContext(ctx).Where("language = ?", requester.Wants).Find(&rooms).Error; err != nil {
		return nil, err
	}

	source := retrieval.MemorySource[string, room]{Items: rooms}
	better := func(a, b retrieval.Scored[room]) bool {
		if a.Score == b.Score {
			return a.Value.ID < b.Value.ID
		}
		return a.Score > b.Score
	}
	retrieve := func(ctx context.Context, language string) ([]retrieval.Scored[room], error) {
		return retrieval.ScanTopK(ctx, source, language, 3, retrieval.ScanConfig[string, room]{
			Score:  func(_ context.Context, _ string, r room) (float64, error) { return float64(r.Popularity), nil },
			Better: better,
		})
	}
	rerank := func(_ context.Context, _ string, rooms []retrieval.Scored[room]) ([]retrieval.Scored[room], error) {
		return rank.Select(nil, rooms, 2, func(candidate retrieval.Scored[room]) (retrieval.Scored[room], bool) {
			r := candidate.Value
			candidate.Score /= 1 + float64(r.LatencyMS)/50
			return candidate, r.Capacity-r.Used >= 2
		}, better), nil
	}
	best, err := matching.NewRanker(retrieve, rerank).Match(ctx, requester.Wants)
	if err != nil {
		return nil, err
	}
	result := make([]room, 0, len(best))
	for _, item := range best {
		result = append(result, item.Value)
	}
	return result, nil
}
