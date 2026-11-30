package history

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/secureprospective/TheWarRoom/internal/commissioner"
	"github.com/secureprospective/TheWarRoom/internal/engine/rookiedraft"
	"github.com/secureprospective/TheWarRoom/internal/leaguerules"
	"github.com/secureprospective/TheWarRoom/internal/nativecheck"
)

// auctionStepsPerPass bounds one pass so a long run of computer turns cannot hold the worker.
const auctionStepsPerPass = 64

// ProcessDueAuction moves every startup auction of the league along, as the app: it records each sale whose
// bid clock has run out, nominates for a computer team on its turn or any team whose nomination clock ran
// out, and bids for the computer teams. ranking nil uses the league's draft.autopickRanking rule.
func (s *Store) ProcessDueAuction(ctx context.Context, league string, facts nativecheck.Facts,
	ranking DraftRanking) error {
	for range auctionStepsPerPass {
		at := s.now()
		records, err := s.nativeRecords(ctx, league)
		if err != nil || len(records) == 0 {
			return err
		}
		acted, err := s.auctionStep(ctx, league, records, at, facts, ranking)
		if err != nil || !acted {
			return err
		}
	}
	return nil
}

// auctionStep records the first step any startup auction owes, and says whether it recorded one.
func (s *Store) auctionStep(ctx context.Context, league string, records []commissioner.Record, at time.Time,
	facts nativecheck.Facts, ranking DraftRanking) (bool, error) {
	for _, key := range commissioner.StartupDraftKeys(records) {
		raw, due, err := commissioner.DueAuctionSale(records, key, at)
		if err != nil {
			return false, fmt.Errorf("auction sale due: %w", err)
		}
		if !due {
			turn, owed, err := commissioner.DueAuctionTurn(records, key, at)
			if err != nil {
				return false, fmt.Errorf("auction turn due: %w", err)
			}
			if !owed {
				continue
			}
			if raw, due, err = s.computerAuctionStep(ctx, league, records, at, turn, facts, ranking); err != nil {
				return false, err
			}
			if !due {
				continue
			}
		}
		raw.Expected = int64(len(records))
		if _, err := s.ExecuteCommissionerWithFacts(ctx, raw, commissioner.DraftAutoPickPrincipal, nil, facts,
			time.UTC); err != nil {
			return false, fmt.Errorf("record auction %s: %w", raw.Command, err)
		}
		return true, nil
	}
	return false, nil
}

// computerAuctionStep is the computer's nomination or bid for the turn: it nominates the first player of the
// team's queue still in the pool, else the best player left by the ranking, at the minimum salary; it bids
// proxy style for the computer team that values the player up most. ok is false when no computer bids.
func (s *Store) computerAuctionStep(ctx context.Context, league string, records []commissioner.Record,
	at time.Time, turn commissioner.AuctionTurn, facts nativecheck.Facts,
	ranking DraftRanking) (commissioner.RawCommand, bool, error) {
	pool, err := commissioner.AuctionPool(records, turn.Key, at, facts)
	if err != nil {
		return commissioner.RawCommand{}, false, fmt.Errorf("auction pool: %w", err)
	}
	ranked, err := s.auctionRanking(ctx, league, records, at, turn.Key, pool, ranking)
	if err != nil {
		return commissioner.RawCommand{}, false, err
	}
	setup, a := turn.Reading.Setup, turn.Reading.Auction
	if turn.Kind == rookiedraft.Nominate {
		player, err := s.computerNominee(ctx, league, turn.Franchise, ranked)
		if err != nil || player == "" {
			return commissioner.RawCommand{}, false, err
		}
		return auctionCommand(league, commissioner.DraftNominate, turn.Key, turn.Franchise, player,
			int64(setup.MinimumSalary), fmt.Sprintf("auction-nominate.%s.%d.%s.%d", league, turn.Key.Season,
				turn.Key.Side, len(a.Sales))+commissioner.AuctionEpoch(records, turn.Key)), true, nil
	}
	rank := slices.Index(ranked, a.Block.Player)
	if rank < 0 {
		rank = len(ranked)
	}
	want, err := commissioner.AuctionWants(records, turn.Key, at, facts, turn.Reading, turn.Computers, a.Block.Player)
	if err != nil {
		return commissioner.RawCommand{}, false, fmt.Errorf("auction wants: %w", err)
	}
	who, amount, ok := setup.ComputerBid(a, rank, want)
	if !ok {
		return commissioner.RawCommand{}, false, nil
	}
	return auctionCommand(league, commissioner.DraftBid, turn.Key, who, a.Block.Player, int64(amount),
		fmt.Sprintf("auction-bid.%s.%d.%s.%s.%s.%d", league, turn.Key.Season, turn.Key.Side, a.Block.Player, who,
			amount)+commissioner.AuctionEpoch(records, turn.Key)), true, nil
}

// auctionRanking orders the pool by the given ranking, else the league's computer ranking rule.
func (s *Store) auctionRanking(ctx context.Context, league string, records []commissioner.Record, at time.Time,
	key commissioner.DraftKey, pool []string, ranking DraftRanking) ([]string, error) {
	if ranking == nil {
		rules, err := commissioner.RulesNow(records, at)
		if err != nil {
			return nil, fmt.Errorf("read league rules: %w", err)
		}
		ranking = DynastyDraftRanking{Store: s, Season: rules.Draft.AutoPickRanking.Value == leaguerules.SeasonRanking}
	}
	ranked, err := ranking.Rank(ctx, league, key.Season, pool)
	if err != nil {
		return nil, fmt.Errorf("rank auction pool: %w", err)
	}
	return ranked, nil
}

// computerNominee is the first player of the franchise's queue still for sale, else the best one left.
func (s *Store) computerNominee(ctx context.Context, league, franchise string, ranked []string) (string, error) {
	if s.draftQueues != nil {
		queue, err := s.draftQueues(ctx, league, franchise)
		if err != nil {
			return "", fmt.Errorf("read draft queue for %s: %w", franchise, err)
		}
		for _, id := range queue {
			if slices.Contains(ranked, id) {
				return id, nil
			}
		}
	}
	if len(ranked) == 0 {
		return "", nil
	}
	return ranked[0], nil
}

func auctionCommand(league, command string, key commissioner.DraftKey, franchise, player string, amount int64,
	request string) commissioner.RawCommand {
	return commissioner.RawCommand{League: league, Command: command, Effective: "now", Visibility: "league",
		Request: request, Reason: "Auction: the app acts for a computer team or a nomination clock that ran out",
		Args: commissioner.RawArgs{Draft: &commissioner.RawDraftArgs{Season: key.Season, Startup: true, Side: key.Side,
			Act: &commissioner.RawDraftAct{Franchise: franchise, Player: player, Amount: amount}}}}
}
