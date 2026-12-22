package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/EmminiX/crosslens-cli/internal/runner"
	"github.com/EmminiX/crosslens-cli/internal/snapshot"
)

type sourceClass struct {
	Class        string `json:"class"`
	Files        int    `json:"files"`
	Bytes        int64  `json:"bytes"`
	SourceTokens int64  `json:"source_tokens"`
}

func hasDirSegment(p string, names ...string) bool {
	parts := strings.Split(p, "/")
	for _, seg := range parts[:len(parts)-1] {
		for _, name := range names {
			if seg == name {
				return true
			}
		}
	}
	return false
}

func isDocTxt(b string) bool {
	switch strings.ToLower(b) {
	case "readme.txt", "license.txt", "notice.txt", "changelog.txt", "changes.txt", "copying.txt":
		return true
	}
	return false
}

func classifySource(files []snapshot.File) []sourceClass {
	classes := []sourceClass{{Class: "tests"}, {Class: "docs"}, {Class: "other"}}
	for _, f := range files {
		i := 2
		b := f.Path[strings.LastIndex(f.Path, "/")+1:]
		if hasDirSegment(f.Path, "tests", "test", "__tests__") || strings.HasSuffix(b, "_test.go") || strings.Contains(b, ".test.") || strings.Contains(b, ".spec.") {
			i = 0
		} else if hasDirSegment(f.Path, "docs") || strings.HasSuffix(b, ".md") || strings.HasSuffix(b, ".rst") || isDocTxt(b) {
			i = 1
		}
		t := tokenEstimate(f.Size)
		classes[i].Files++
		classes[i].Bytes += f.Size
		classes[i].SourceTokens += t
	}
	return classes
}

type costEstimateDoc struct {
	Status           string   `json:"status"`
	Provider         *string  `json:"provider"`
	Model            *string  `json:"model"`
	InputTokens      int64    `json:"input_tokens"`
	OutputTokens     int64    `json:"output_tokens"`
	Passes           int      `json:"passes"`
	MicroUSD         *int64   `json:"micro_usd"`
	PricesRecordedOn *string  `json:"prices_recorded_on"`
	Assumptions      []string `json:"assumptions"`
	OmittedCosts     []string `json:"omitted_costs"`
}

type estimateOverflowError struct{}

func (estimateOverflowError) Error() string   { return "estimate overflow" }
func (estimateOverflowError) ExitCode() int   { return exitInput }
func (estimateOverflowError) ErrCode() string { return "estimate-overflow" }

func mul64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if a > 0 && b > 0 && a <= math.MaxInt64/b {
		return a * b, true
	}
	return 0, false
}

func add64(a, b int64) (int64, bool) {
	if a <= math.MaxInt64-b {
		return a + b, true
	}
	return 0, false
}

func parsePreviewCost(p parsed, S int64, passes int) (costEstimateDoc, string, error) {
	provs, hasProv := p.flags["provider"]
	mods, hasMod := p.flags["model"]
	outs, hasOut := p.flags["output-tokens"]
	if hasProv != hasMod || (hasProv && (len(provs) != 1 || provs[0] == "" || len(mods) != 1 || mods[0] == "")) {
		return costEstimateDoc{}, "", errors.New("give --provider and --model once each together")
	}
	if hasOut && !hasProv {
		return costEstimateDoc{}, "", errors.New("--output-tokens requires --provider and --model")
	}
	var outPerPass int64 = 16000
	if hasOut {
		n, err := strconv.ParseInt(outs[0], 10, 64)
		if err != nil || n <= 0 || len(outs) != 1 {
			return costEstimateDoc{}, "", errors.New("--output-tokens must be a positive whole number")
		}
		outPerPass = n
	}
	P := passes
	if P <= 0 {
		P = 1
	}
	inTok, ok1 := mul64(int64(P), S)
	outTok, ok2 := mul64(int64(P), outPerPass)
	if !ok1 || !ok2 {
		return costEstimateDoc{}, "", estimateOverflowError{}
	}
	asmp := []string{"full-read reference for one source read per declared pass and a stated output allowance", "not a spending cap"}
	omit := []string{"packet", "repeated context", "searches", "critique", "retries"}
	if !hasProv {
		return costEstimateDoc{Status: "model-required", InputTokens: inTok, OutputTokens: outTok, Passes: P, Assumptions: asmp, OmittedCosts: omit},
			"cost estimate: unavailable; select --provider and --model; harness spend is not measured or bounded by crosslens", nil
	}
	prv, mdl := provs[0], mods[0]
	prices, err := runner.DefaultPrices()
	if err != nil {
		return costEstimateDoc{}, "", err
	}
	price, err := prices.Lookup(prv, mdl)
	if err != nil {
		return costEstimateDoc{Status: "unpriced", Provider: &prv, Model: &mdl, InputTokens: inTok, OutputTokens: outTok, Passes: P, Assumptions: asmp, OmittedCosts: omit},
			fmt.Sprintf("cost estimate (full-read reference, %s/%s): unavailable; no recorded price; run with --max-usd is refused (exit 3); --max-tokens does not bound USD", prv, mdl), nil
	}
	c1, ok1 := mul64(inTok, price.InputMicroUSDPerMTok)
	c2, ok2 := mul64(outTok, price.OutputMicroUSDPerMTok)
	sum, ok3 := add64(c1, c2)
	tot, ok4 := add64(sum, 999_999)
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return costEstimateDoc{}, "", estimateOverflowError{}
	}
	usd := tot / 1_000_000
	rec := price.RecordedOn
	return costEstimateDoc{Status: "available", Provider: &prv, Model: &mdl, InputTokens: inTok, OutputTokens: outTok, Passes: P, MicroUSD: &usd, PricesRecordedOn: &rec, Assumptions: asmp, OmittedCosts: omit},
		fmt.Sprintf("cost estimate (full-read reference, %s/%s): USD %d.%06d; input %d tokens; output allowance %d tokens; %d passes; prices %s; excludes packet, repeated context, searches, critique and retries; not a spending cap", prv, mdl, usd/1_000_000, usd%1_000_000, inTok, outTok, P, rec), nil
}

func previewCoverageText(mode string) string {
	switch mode {
	case "full":
		return "coverage: full; every selected file must be declared read and served in full to each pass"
	case "sample":
		return "coverage: sample; the packet allows an explicit subset; every other file needs a skipped reason. The run always ends partial with reason coverage mode sample."
	default:
		return "coverage: declared; declared coverage only; direct harness reads are not observed."
	}
}
