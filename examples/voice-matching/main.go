// Voice matching selects an available partner with compatible language preferences.
package main

import (
	"context"
	"fmt"
	"log"
	"slices"

	"stepharbor/src/matching"
	"stepharbor/src/rank"
)

type speaker struct {
	Name, Language, WantsLanguage string
	Available                     bool
	WaitSeconds                   int
	Blocked                       []string
}

func main() {
	requester := speaker{Name: "Lin", Language: "zh", WantsLanguage: "en", Blocked: []string{"Alex"}}
	waiting := []speaker{
		{Name: "Alex", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 90},
		{Name: "Jo", Language: "en", WantsLanguage: "es", Available: true, WaitSeconds: 70},
		{Name: "Kai", Language: "en", WantsLanguage: "zh", WaitSeconds: 60},
		{Name: "Morgan", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 50, Blocked: []string{"Lin"}},
		{Name: "Sam", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 30},
		{Name: "Riley", Language: "en", WantsLanguage: "zh", Available: true, WaitSeconds: 40},
	}
	matcher := matching.New(
		func(context.Context, speaker) ([]speaker, error) { return waiting, nil },
		func(requester speaker, candidates []speaker) []speaker {
			return rank.Select(nil, candidates, 1, func(candidate speaker) (speaker, bool) {
				compatible := candidate.Available && candidate.Name != requester.Name &&
					candidate.Language == requester.WantsLanguage && candidate.WantsLanguage == requester.Language &&
					!slices.Contains(requester.Blocked, candidate.Name) &&
					!slices.Contains(candidate.Blocked, requester.Name)
				return candidate, compatible
			}, func(a, b speaker) bool {
				if a.WaitSeconds == b.WaitSeconds {
					return a.Name < b.Name
				}
				return a.WaitSeconds > b.WaitSeconds
			})
		},
		nil,
	)
	matches, err := matcher.Match(context.Background(), requester)
	if err != nil {
		log.Fatal(err)
	}
	if len(matches) == 0 {
		fmt.Printf("%s has no compatible partner\n", requester.Name)
		return
	}
	fmt.Printf("%s matched with %s (waiting %ds)\n", requester.Name, matches[0].Name, matches[0].WaitSeconds)
}
