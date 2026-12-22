package issues

import (
	"context"
	"errors"
	"math"

	"still/internal/change"
	"still/internal/store"
)

const rankGap = 1 << 20

// Project-wide order: append goes after every issue (hence also after
// every issue in the destination column). For a placement before an anchor,
// its immediate predecessor may belong to an entirely different column.
// Reserve enough space for the entire append group before assigning its
// ranks. A rebalance must not invalidate an earlier draft in the same edit.
func position(ctx context.Context, tx *change.Tx, anchor *store.Issue, count int) (int64, error) {
	for attempt := 0; attempt < 2; attempt++ {
		if anchor == nil {
			last, err := tx.Q.LastRank(ctx, tx.ProjectID)
			if err != nil {
				return 0, err
			}
			if last <= math.MaxInt64-int64(count)*rankGap {
				return last + rankGap, nil
			}
		} else {
			prev, err := tx.Q.RankBefore(ctx, store.RankBeforeParams{ProjectID: tx.ProjectID, Rank: anchor.Rank})
			if err != nil {
				return 0, err
			}
			if prev >= 0 && anchor.Rank > prev && anchor.Rank-prev > 1 {
				return prev + (anchor.Rank-prev)/2, nil
			}
		}
		if attempt == 1 {
			break
		}
		// The project lock excludes competing writers and the deferrable
		// unique constraint permits transient overlaps during renumbering.
		if err := tx.Q.RebalanceRanks(ctx, store.RebalanceRanksParams{ProjectID: tx.ProjectID, Gap: rankGap}); err != nil {
			return 0, err
		}
		if anchor != nil {
			refreshed, err := tx.Q.LiveIssue(ctx, store.LiveIssueParams{ProjectID: tx.ProjectID, ID: anchor.ID})
			if err != nil {
				return 0, err
			}
			anchor = &refreshed
		}
	}
	return 0, errors.New("no rank available after rebalance")
}
