package history

import (
	"context"
	"fmt"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// salesPerPass bounds one pass so a long-stalled auction cannot hold the worker.
const salesPerPass = 64

// ProcessDueAuctionSales records, as the app, every auction sale whose bid clock has run out, oldest first.
func (s *Store) ProcessDueAuctionSales(ctx context.Context, league string, facts nativecheck.Facts) error {
	for made := 0; made < salesPerPass; made++ {
		at := s.now()
		records, err := s.nativeRecords(ctx, league)
		if err != nil || len(records) == 0 {
			return err
		}
		recorded := false
		for _, key := range commissioner.StartupDraftKeys(records) {
			sale, due, err := commissioner.DueAuctionSale(records, key, at)
			if err != nil {
				return fmt.Errorf("auction sale due: %w", err)
			}
			if !due {
				continue
			}
			sale.Expected = int64(len(records))
			if _, err := s.ExecuteCommissionerWithFacts(ctx, sale, commissioner.DraftAutoPickPrincipal, nil, facts,
				time.UTC); err != nil {
				return fmt.Errorf("record auction sale: %w", err)
			}
			recorded = true
			break
		}
		if !recorded {
			return nil
		}
	}
	return nil
}
