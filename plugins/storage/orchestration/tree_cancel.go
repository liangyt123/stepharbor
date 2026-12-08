package orchestration

import (
	"context"

	"github.com/liangyt123/stepharbor/plugins/storage/internal/joinutil"
)

const treePageSize = joinutil.TreePageSize

type treeGroup = joinutil.TreeGroup

func (s *SQL) tree() joinutil.Tree {
	return joinutil.Tree{
		Groups: joinutil.Groups{List: s.listTreeGroups, Cancel: s.Cancel},
		Begin: func(ctx context.Context, id, kind, version, reason string) (joinutil.TreeIntent, error) {
			row, err := s.beginTreeCancellation(ctx, id, kind, version, reason)
			return joinutil.TreeIntent(row), err
		},
		Finish: s.finishTreeCancellation,
		Pending: func(ctx context.Context, after string) ([]joinutil.TreeIntent, error) {
			rows, err := s.pendingTreeCancellations(ctx, after)
			if err != nil {
				return nil, err
			}
			out := make([]joinutil.TreeIntent, len(rows))
			for i, row := range rows {
				out[i] = joinutil.TreeIntent(row)
			}
			return out, nil
		},
	}
}

func (s *SQL) CancelTree(ctx context.Context, id, kind, version, reason string) error {
	return s.tree().CancelTree(ctx, id, kind, version, reason)
}

func (s *SQL) RunTreeRecovery(ctx context.Context, report func(error)) {
	s.tree().RunTreeRecovery(ctx, report)
}
