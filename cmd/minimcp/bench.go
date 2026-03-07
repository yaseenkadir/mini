package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"text/tabwriter"

	"github.com/minimcp/minimcp/internal/bench"
)

func runBench(args []string) {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	server := fs.String("server", "", "only benchmark this server (default: all)")
	benchDir := fs.String("bench-dir", "benchmarks", "path to benchmarks/ directory")
	fs.Parse(args)

	cases, err := bench.LoadFixtures(*benchDir)
	if err != nil {
		fatalf("load fixtures: %v", err)
	}
	if len(cases) == 0 {
		fmt.Println("no fixtures found in", *benchDir)
		return
	}

	if *server != "" {
		filtered := cases[:0]
		for _, c := range cases {
			if c.Server == *server {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) == 0 {
			fatalf("no fixtures found for server %q", *server)
		}
		cases = filtered
	}

	sort.Slice(cases, func(i, j int) bool {
		if cases[i].Server != cases[j].Server {
			return cases[i].Server < cases[j].Server
		}
		return cases[i].Tool < cases[j].Tool
	})

	defaults := bench.DefaultProjectionDefaults()
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SERVER\tTOOL\tMODE\tTOKENS\tBYTES\tREDUCTION")

	for _, c := range cases {
		results := bench.Measure(c, defaults)
		if len(results) == 0 {
			continue
		}
		rawTokens := results[0].Tokens
		for _, r := range results {
			reduction := "-"
			if r.Mode != "raw" && rawTokens > 0 {
				pct := 100.0 * float64(rawTokens-r.Tokens) / float64(rawTokens)
				reduction = fmt.Sprintf("%.1f%%", pct)
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%s\n",
				r.Server, r.Tool, r.Mode, r.Tokens, r.Bytes, reduction)
		}
	}
	w.Flush()
}
