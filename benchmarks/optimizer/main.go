// Command optimizer searches StepHarbor DAG execution recipes using real local trials.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	"github.com/liangyt123/stepharbor/src/search"
)

func loadProposals(path string) ([]proposal, error) {
	if path == "" {
		return defaults(), nil
	}
	input, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	const maxBytes = 32 << 10
	info, err := input.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return nil, errors.New("proposal file must be a regular JSON file of at most 32 KiB")
	}
	dec := json.NewDecoder(io.LimitReader(input, maxBytes))
	dec.DisallowUnknownFields()
	var out []proposal
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("proposal file must contain exactly one JSON array")
	}
	return out, validateProposals(out)
}

func optimize(ctx context.Context, proposals []proposal) (out search.State[board, trial], err error) {
	if err := validateProposals(proposals); err != nil {
		return out, err
	}
	// Search owns candidate ordering, durable per-round receipts and the
	// shared checkpoint. A single evaluator keeps wall-clock trials isolated.
	app, err := stepharbor.Open(ctx, preset.Memory(preset.WithWorkers(1)))
	if err != nil {
		return out, err
	}
	defer func() { err = errors.Join(err, closeApp(ctx, app)) }()
	strategy, child, err := setup()
	if err != nil {
		return out, err
	}
	handle, err := stepharbor.BindSearch(app, "dag-optimizer", "1", limits, strategy, child)
	if err != nil {
		return out, err
	}
	if err := app.Start(ctx); err != nil {
		return out, err
	}
	out, err = handle.Run(ctx, "local", board{Proposals: proposals, Selected: baseline})
	if err == nil && out.Status == search.TimedOut {
		err = errors.New("search exhausted its round timeout")
	}
	return out, err
}

type report struct {
	Baseline recipe        `json:"baseline_recipe"`
	Status   search.Status `json:"status"`
	Rounds   int           `json:"rounds"`
	Trials   int           `json:"trials"`
	Elapsed  int64         `json:"elapsed_ns"`
	Board    board         `json:"board"`
}

func main() {
	path := flag.String("proposals", "", "JSON file with up to three typed proposals per team")
	previous := flag.String("expand", "", "optimizer report containing an accepted recipe to revalidate at larger scope")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if *previous != "" {
		if *path != "" {
			log.Fatal("choose either -expand or -proposals")
		}
		selected, err := loadPromotedRecipe(*previous)
		if err != nil {
			log.Fatal(err)
		}
		result, err := expand(ctx, selected)
		writeReport(result, err)
		return
	}
	proposals, err := loadProposals(*path)
	if err != nil {
		log.Fatal(err)
	}
	start := time.Now()
	result, err := optimize(ctx, proposals)
	summary := report{
		Baseline: baseline, Status: result.Status, Rounds: result.Round, Trials: result.Issued,
		Elapsed: time.Since(start).Nanoseconds(), Board: result.Data,
	}
	writeReport(summary, err)
}

func writeReport(summary any, err error) {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if writeErr := enc.Encode(summary); writeErr != nil {
		log.Fatal(writeErr)
	}
	if err != nil {
		log.Fatal(err)
	}
}
