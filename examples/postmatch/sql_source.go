package main

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/similarity"
)

type personaRow struct {
	ID        string `gorm:"primaryKey;size:64;index:idx_persona_scan,priority:3"`
	Name      string `gorm:"size:128"`
	OwnerID   string `gorm:"size:64;index"`
	Interests string `gorm:"type:text"`
	Active    bool   `gorm:"index:idx_persona_scan,priority:1"`
	Topic     string `gorm:"size:64;index"`
	Vector    string `gorm:"type:text"`
	Norm      float64
	Shard     string `gorm:"size:64;index:idx_persona_scan,priority:2"`
}

func (personaRow) TableName() string { return "recommend_personas" }

type memoryRow struct {
	PersonaID string `gorm:"primaryKey;size:64"`
	Version   int    `gorm:"primaryKey;autoIncrement:false"`
	Ordinal   int    `gorm:"primaryKey;autoIncrement:false"`
	Vector    string `gorm:"type:text"`
}

func (memoryRow) TableName() string { return "recommend_memories" }

type sqlPeopleSource struct{ db *gorm.DB }

func (s sqlPeopleSource) Shards(ctx context.Context, _ matchQuery) ([]string, error) {
	var shards []string
	err := s.db.WithContext(ctx).Model(&personaRow{}).Where("active = ?", true).Distinct().Order("shard").Pluck("shard", &shards).Error
	return shards, err
}

func (s sqlPeopleSource) Page(ctx context.Context, q matchQuery, shard, cursor string, limit int) ([]persona, string, error) {
	var rows []personaRow
	query := s.db.WithContext(ctx).Where("active = ? AND shard = ? AND owner_id <> ?", true, shard, q.OwnerID)
	if cursor != "" {
		query = query.Where("id > ?", cursor)
	}
	if err := query.Order("id").Limit(limit).Find(&rows).Error; err != nil {
		return nil, "", err
	}
	people := make([]persona, 0, len(rows))
	for _, row := range rows {
		var interests []string
		var vector []float32
		if err := json.Unmarshal([]byte(row.Interests), &interests); err != nil {
			return nil, "", err
		}
		if err := json.Unmarshal([]byte(row.Vector), &vector); err != nil {
			return nil, "", err
		}
		norm := row.Norm
		if norm == 0 {
			norm = similarity.SquaredNorm(vector)
		}
		people = append(people, persona{ID: row.ID, Name: row.Name, OwnerID: row.OwnerID, Interests: interests, Active: row.Active, Topic: row.Topic, Vector: vector, Norm: norm})
	}
	next := ""
	if len(rows) == limit {
		next = rows[len(rows)-1].ID
	}
	return people, next, nil
}

type sqlMemoryLoader struct{ db *gorm.DB }

func (l sqlMemoryLoader) GetMany(ctx context.Context, version int, ids []string) (map[string][][]float32, error) {
	result := make(map[string][][]float32, len(ids))
	if len(ids) == 0 {
		return result, nil
	}
	var rows []memoryRow
	err := l.db.WithContext(ctx).Where("version = ? AND persona_id IN ?", version, ids).Order("persona_id, ordinal").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		var vector []float32
		if err := json.Unmarshal([]byte(row.Vector), &vector); err != nil {
			return nil, err
		}
		result[row.PersonaID] = append(result[row.PersonaID], vector)
	}
	return result, nil
}
