package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
)

func consumerCI(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New(qualityUsage)
	}
	switch args[0] {
	case "--help", "help":
		fmt.Println(qualityUsage)
		return nil
	case "run":
		return quality(ctx, append([]string{"check"}, args[1:]...))
	case "init":
		flags := flag.NewFlagSet("ci init", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		ref := flags.String("ref", "", "reviewed upstream full commit SHA")
		cgo := flags.Bool("cgo", false, "enable CGO for the consumer")
		race := flags.Bool("race", false, "enable race tests")
		if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
			fmt.Println(qualityUsage)
			return nil
		} else if err != nil || flags.NArg() != 0 {
			return errors.New(qualityUsage)
		}
		root, err := projectRoot(ctx)
		if err != nil {
			return err
		}
		return installConsumerCI(root, *ref, *cgo, *race)
	default:
		return errors.New(qualityUsage)
	}
}

func installConsumerCI(root, ref string, cgo, race bool) error {
	if !commitSHA.MatchString(ref) || race && !cgo {
		return errors.New("ci init requires a reviewed full commit SHA; --race requires --cgo")
	}
	dir, err := ensureDirectories(root, ".github/workflows")
	if err != nil {
		return err
	}
	data := fmt.Sprintf(`name: StepHarbor consumer
on:
  push:
  pull_request:
  workflow_dispatch:
permissions:
  contents: read
jobs:
  quality:
    uses: liangyt123/stepharbor/.github/workflows/consumer-ci.yml@%s
    with:
      cgo: %t
      race: %t
`, ref, cgo, race)
	path := filepath.Join(dir, "stepharbor-consumer.yml")
	if err := createFile(path, []byte(data)); err != nil {
		return fmt.Errorf("create consumer workflow (existing files are preserved): %w", err)
	}
	fmt.Println("Created .github/workflows/stepharbor-consumer.yml; review and commit it")
	return nil
}
