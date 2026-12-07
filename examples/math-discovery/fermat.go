package main

import (
	"context"
	"fmt"
	"math/big"
	"strings"
)

// Curated background, not a model verdict or a comprehensive novelty search.
const fermatFacts = "For positive integers x,y,z, x^n+y^n=z^n has no solutions for n>2 (Fermat's Last Theorem, Wiles/Taylor-Wiles, 1995; https://mathworld.wolfram.com/FermatsLastTheorem.html). For n=2, (3,4,5) is a solution. Mixed exponents x^p+y^q=z^r are different equations; some signatures are already solved. See the survey https://arxiv.org/abs/2412.11933. Finite enumeration neither proves an infinite claim nor establishes novelty."

func fermatTopic(s string) bool {
	s = strings.ToLower(s)
	for _, key := range []string{"fermat equation", "fermat-type", "fermat's last theorem", "fermat last theorem", "generalized fermat", "generalised fermat", "费马型", "费马方程", "费马大定理", "費馬型", "費馬方程", "費馬大定理"} {
		if strings.Contains(s, key) {
			return true
		}
	}
	return false
}

// Distinct signatures prevent repetition. The first is a positive control,
// not a claim that Pythagorean triples are unexplored.
var fermatSignatures = [][3]int{{2, 2, 2}, {2, 3, 4}, {2, 3, 5}, {2, 3, 7}, {2, 5, 7}, {3, 3, 4}, {3, 4, 5}, {4, 4, 5}}

type FermatSweep struct {
	P, Q, R, Bound              int
	Pairs, Solutions, Primitive int
	Examples                    [][3]int
}

func fermatGCD(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// Enumerate all ordered positive x,y <= Bound. An exact power index
// determines whether z in the same range exists. No model verdict is used.
func fermatSweep(ctx context.Context, p, q, r, bound int) (FermatSweep, error) {
	out := FermatSweep{P: p, Q: q, R: r, Bound: bound}
	if min(p, q, r) < 2 || max(p, q, r) > 8 || bound < 1 || bound > 1024 {
		return out, fmt.Errorf("invalid Fermat sweep bounds")
	}
	powers := func(n int) []*big.Int {
		a := make([]*big.Int, bound+1)
		for i := 1; i <= bound; i++ {
			a[i] = new(big.Int).Exp(big.NewInt(int64(i)), big.NewInt(int64(n)), nil)
		}
		return a
	}
	xs, ys, zs := powers(p), powers(q), powers(r)
	index := make(map[string]int, bound)
	for z := 1; z <= bound; z++ {
		index[zs[z].String()] = z
	}
	var sum big.Int
	for x := 1; x <= bound; x++ {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		for y := 1; y <= bound; y++ {
			out.Pairs++
			z := index[sum.Add(xs[x], ys[y]).String()]
			if z == 0 {
				continue
			}
			out.Solutions++
			if fermatGCD(fermatGCD(x, y), z) == 1 {
				out.Primitive++
			}
			if len(out.Examples) < 8 {
				out.Examples = append(out.Examples, [3]int{x, y, z})
			}
		}
	}
	return out, nil
}

func sweepText(s FermatSweep) string {
	return fmt.Sprintf("x^%d+y^%d=z^%d, 1<=x,y,z<=%d: %d ordered pairs, %d solutions, %d primitive, sample=%v. Finite evidence only.", s.P, s.Q, s.R, s.Bound, s.Pairs, s.Solutions, s.Primitive, s.Examples)
}
