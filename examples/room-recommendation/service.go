package main

import (
	"context"
	"net/http"
	"path/filepath"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	"github.com/liangyt123/stepharbor/plugins/matching"
	"github.com/liangyt123/stepharbor/plugins/retrieval"
	"github.com/liangyt123/stepharbor/src/rank"
)

type room struct {
	Name       string `gorm:"primaryKey"`
	Language   string
	Topic      string
	Popularity float64
}

type liveStatus struct {
	Name      string `gorm:"primaryKey"`
	OpenSeats int
	LatencyMS int
}

type query struct {
	Language, Topic string
}

func openService(ctx context.Context, dir string) (http.Handler, func(), error) {
	db, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "rooms.db"))
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (http.Handler, func(), error) {
		closeDB()
		return nil, nil, err
	}
	if err := db.AutoMigrate(&room{}, &liveStatus{}); err != nil {
		return fail(err)
	}
	catalog := []room{
		{"Go Lounge", "en", "go", 1},
		{"Go Clinic", "en", "go", .8},
		{"Go Workshop", "en", "go", .6},
		{"Open Mic", "en", "music", .9},
		{"Go 中文交流", "zh", "go", 1},
	}
	live := []liveStatus{{"Go Lounge", 0, 20}, {"Go Clinic", 2, 90}, {"Go Workshop", 4, 20}, {"Open Mic", 3, 30}, {"Go 中文交流", 3, 30}}
	if err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&catalog).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&live).Error
	}); err != nil {
		return fail(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /recommendations", func(w http.ResponseWriter, r *http.Request) {
		q := query{Language: r.URL.Query().Get("language"), Topic: r.URL.Query().Get("topic")}
		if q.Language == "" || q.Topic == "" || len(q.Language) > 32 || len(q.Topic) > 64 {
			http.Error(w, "invalid query", 400)
			return
		}
		results, err := recommend(r.Context(), db, q)
		if err != nil {
			http.Error(w, "recommendations unavailable", 500)
			return
		}
		demoruntime.JSON(w, 200, results)
	})
	return mux, closeDB, nil
}

func recommend(ctx context.Context, db *gorm.DB, q query) ([]retrieval.Scored[room], error) {
	// Load bounded catalog candidates before querying live status.
	var catalog []room
	if err := db.WithContext(ctx).Where("language = ? AND topic = ?", q.Language, q.Topic).Order("popularity DESC, name").Limit(3).Find(&catalog).Error; err != nil {
		return nil, err
	}
	source := retrieval.MemorySource[query, room]{Items: catalog, Shard: func(_ query, r room) string { return r.Topic }}
	better := func(a, b retrieval.Scored[room]) bool {
		if a.Score == b.Score {
			return a.Value.Name < b.Value.Name
		}
		return a.Score > b.Score
	}
	// Define domain eligibility, cheap scoring and deterministic tie-breaking.
	strategy, err := retrieval.NewStrategy(source, retrieval.ScanConfig[query, room]{
		PageSize: 2,
		Eligible: func(_ context.Context, q query, r room) (bool, error) {
			return r.Language == q.Language && r.Topic == q.Topic, nil
		},
		Score: func(_ context.Context, _ query, r room) (float64, error) {
			return r.Popularity, nil
		},
		Better: better,
	})
	if err != nil {
		return nil, err
	}
	// Keep only the top three catalog candidates before checking live signals.
	retrieveCandidates := func(ctx context.Context, q query) ([]retrieval.Scored[room], error) {
		return strategy.TopK(ctx, q, 3)
	}
	// Reject full rooms and penalize latency; select the best two remaining candidates.
	rerankCandidates := func(ctx context.Context, _ query, rooms []retrieval.Scored[room]) ([]retrieval.Scored[room], error) {
		names := make([]string, 0, len(rooms))
		for _, r := range rooms {
			names = append(names, r.Value.Name)
		}
		var rows []liveStatus
		if len(names) > 0 {
			if err := db.WithContext(ctx).Where("name IN ?", names).Find(&rows).Error; err != nil {
				return nil, err
			}
		}
		live := make(map[string]liveStatus, len(rows))
		for _, row := range rows {
			live[row.Name] = row
		}
		return rank.Select(nil, rooms, 2, func(r retrieval.Scored[room]) (retrieval.Scored[room], bool) {
			status, ok := live[r.Value.Name]
			if !ok || status.OpenSeats <= 0 {
				return r, false
			}
			r.Score = r.Score / (1 + float64(status.LatencyMS)/50)
			return r, true
		}, better), nil
	}

	return matching.NewRanker(retrieveCandidates, rerankCandidates).Match(ctx, q)
}
