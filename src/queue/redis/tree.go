package redis

import (
	"context"
	"errors"
)

// TreeGroup is the metadata needed to traverse a retained join group.
type TreeGroup struct {
	ID       string
	Expected int
}

// TreeGroups reads an ordered page without loading child results.
func (s Store) TreeGroups(ctx context.Context, parent, after string, limit int) ([]TreeGroup, error) {
	if !validText(parent, 128) || (after != "" && !validGroupID(after)) || limit < 1 || limit > 1000 {
		return nil, errors.New("queue redis: invalid tree page")
	}
	reply, err := s.run(ctx, "tree_groups", request{ID: parent, After: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	rows, ok := reply.([]interface{})
	if !ok || len(rows) > limit {
		return nil, errors.New("queue redis: invalid tree page response")
	}
	out := make([]TreeGroup, 0, len(rows))
	for _, row := range rows {
		fields, ok := row.([]interface{})
		if !ok || len(fields) != 2 {
			return nil, errors.New("queue redis: invalid tree row")
		}
		id, idOK := fields[0].(string)
		count, countOK := fields[1].(int64)
		if !idOK || !countOK || !validGroupID(id) || id <= after || count < 1 || count > 1000 {
			return nil, errors.New("queue redis: invalid tree lineage")
		}
		out = append(out, TreeGroup{ID: id, Expected: int(count)})
		after = id
	}
	return out, nil
}
