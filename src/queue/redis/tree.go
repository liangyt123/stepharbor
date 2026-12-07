package redis

import (
	"context"
	"errors"
	"strings"

	"github.com/liangyt123/stepharbor/src/queue"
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

// TreeCancellation records the original cancellation request.
type TreeCancellation struct {
	ID       string
	Reason   string
	Finished bool
}

func (s Store) BeginTreeCancellation(ctx context.Context, id, kind, version, reason string) (TreeCancellation, error) {
	var out TreeCancellation
	if !validText(id, 128) || strings.HasPrefix(id, "child:") || !validText(kind, 255) || strings.HasSuffix(kind, ".*") || !validText(version, 128) || !validText(reason, 2048) {
		return out, errors.New("queue redis: invalid root cancellation")
	}
	reply, err := s.run(ctx, "begin_tree_cancel", request{ID: id, Kind: kind, Version: version, Cause: reason})
	if errors.Is(err, ErrJobMissing) {
		return out, queue.ErrJobNotFound
	}
	if err != nil {
		return out, err
	}
	fields, ok := reply.([]interface{})
	if !ok || len(fields) != 2 {
		return out, errors.New("queue redis: invalid cancellation response")
	}
	original, reasonOK := fields[0].(string)
	finished, finishedOK := fields[1].(int64)
	if !reasonOK || !finishedOK || !validText(original, 2048) || (finished != 0 && finished != 1) {
		return out, errors.New("queue redis: invalid cancellation record")
	}
	s.Wakeup.NotifyResult(id)
	return TreeCancellation{ID: id, Reason: original, Finished: finished == 1}, nil
}

func (s Store) FinishTreeCancellation(ctx context.Context, id string) error {
	if !validText(id, 128) {
		return errors.New("queue redis: invalid cancellation identity")
	}
	_, err := s.run(ctx, "finish_tree_cancel", request{ID: id})
	return err
}

func (s Store) PendingTreeCancellations(ctx context.Context, after string, limit int) ([]TreeCancellation, error) {
	if (after != "" && !validText(after, 128)) || limit < 1 || limit > 1000 {
		return nil, errors.New("queue redis: invalid cancellation page")
	}
	reply, err := s.run(ctx, "pending_tree_cancels", request{After: after, Limit: limit})
	if err != nil {
		return nil, err
	}
	rows, ok := reply.([]interface{})
	if !ok || len(rows) > limit {
		return nil, errors.New("queue redis: invalid cancellation page response")
	}
	out := make([]TreeCancellation, 0, len(rows))
	for _, row := range rows {
		fields, ok := row.([]interface{})
		if !ok || len(fields) != 2 {
			return nil, errors.New("queue redis: invalid cancellation row")
		}
		id, idOK := fields[0].(string)
		reason, reasonOK := fields[1].(string)
		if !idOK || !reasonOK || !validText(id, 128) || id <= after || !validText(reason, 2048) {
			return nil, errors.New("queue redis: invalid cancellation record")
		}
		out = append(out, TreeCancellation{ID: id, Reason: reason})
		after = id
	}
	return out, nil
}
