package main

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/liangyt123/stepharbor/examples/internal/demoruntime"
	"github.com/liangyt123/stepharbor/plugins/matching"
	"github.com/liangyt123/stepharbor/src/rank"
)

type speaker struct {
	Name          string `gorm:"primaryKey"`
	Language      string
	WantsLanguage string
	Available     bool
	WaitSeconds   int
	Blocked       []string `gorm:"serializer:json"`
}

func openService(ctx context.Context, dir string) (http.Handler, func(), error) {
	db, closeDB, err := demoruntime.OpenSQLite(filepath.Join(dir, "speakers.db"))
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (http.Handler, func(), error) {
		closeDB()
		return nil, nil, err
	}
	if err := db.AutoMigrate(&speaker{}); err != nil {
		return fail(err)
	}
	requester := speaker{Name: "Lin", Language: "zh", WantsLanguage: "en", Blocked: []string{"Alex"}}
	waiting := []speaker{
		{Name: "Alex", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 90},
		{Name: "Jo", Language: "en", WantsLanguage: "es", Available: true, WaitSeconds: 70},
		{Name: "Kai", Language: "en", WantsLanguage: "zh", WaitSeconds: 60},
		{Name: "Morgan", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 50, Blocked: []string{"Lin"}},
		{Name: "Sam", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 30},
		{Name: "Riley", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 40},
	}
	waiting = append(waiting, requester)
	if err := db.WithContext(ctx).Clauses(clause.OnConflict{DoNothing: true}).Create(&waiting).Error; err != nil {
		return fail(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /matches/{name}", func(w http.ResponseWriter, r *http.Request) {
		var requester speaker
		if err := db.WithContext(r.Context()).First(&requester, "name = ?", r.PathValue("name")).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				http.NotFound(w, r)
			} else {
				http.Error(w, "requester unavailable", 500)
			}
			return
		}
		matches, err := recommend(r.Context(), db, requester)
		if err != nil {
			http.Error(w, "matching unavailable", 500)
			return
		}
		// Read-only candidate selection, not an exclusive reservation.
		if len(matches) == 0 {
			demoruntime.JSON(w, 200, map[string]any{"match": nil})
			return
		}
		demoruntime.JSON(w, 200, map[string]any{"match": map[string]any{"name": matches[0].Name, "waitSeconds": matches[0].WaitSeconds}})
	})
	return mux, closeDB, nil
}

func recommend(ctx context.Context, db *gorm.DB, requester speaker) ([]speaker, error) {
	matcher := matching.New(
		func(ctx context.Context, requester speaker) ([]speaker, error) {
			var waiting []speaker
			err := db.WithContext(ctx).Where("available = ? AND language = ? AND wants_language = ?", true, requester.WantsLanguage, requester.Language).Order("wait_seconds DESC, name").Find(&waiting).Error
			return waiting, err
		},
		func(requester speaker, candidates []speaker) []speaker {
			return rank.Select(nil, candidates, 1, func(candidate speaker) (speaker, bool) {
				// Require mutual language compatibility, availability, and consent boundaries.
				compatible := candidate.Available && candidate.Name != requester.Name &&
					candidate.Language == requester.WantsLanguage && candidate.WantsLanguage == requester.Language &&
					!slices.Contains(requester.Blocked, candidate.Name) &&
					!slices.Contains(candidate.Blocked, requester.Name)
				return candidate, compatible
			}, func(a, b speaker) bool {
				if a.WaitSeconds == b.WaitSeconds {
					return a.Name < b.Name
				}
				// Prefer the longest waiting compatible speaker; name breaks ties.
				return a.WaitSeconds > b.WaitSeconds
			})
		},
		nil,
	)
	return matcher.Match(ctx, requester)
}
