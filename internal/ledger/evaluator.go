// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package ledger

import (
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strings"

	"orangecount/internal/diagnostic"
	"orangecount/internal/source"
)

// flagMerging marks the internal legs an AVERAGE booking generates to remove
// old lots and refill the merged lot, mirroring Beancount's FLAG_MERGING. It is
// diagnostic/display metadata only; booking logic is unaffected by flag.
const (
	flagMerging = "M"
)

// AVERAGE rejection reasons. The default E-EVAL-INVENTORY catalog text is kept
// for oversell; these more specific texts explain the other refusals.
const (
	averageRejectExplicitCost   = "AVERAGE booking does not allow an explicit cost on a reducing posting"
	averageRejectMixedCurrency  = "AVERAGE booking cannot merge lots with mixed cost currencies"
	averageRejectEmptyInventory = "AVERAGE booking does not support short positions or empty inventory reduction"
)

// EvalOptions controls deterministic compatibility behavior. A zero tolerance
// requests exact balancing; when InferDecimalTolerance is true, transaction
// tolerances are inferred from the decimal places present in their postings.
type EvalOptions struct {
	SemanticsProfile      SemanticsProfile
	DefaultTolerance      Decimal
	InferDecimalTolerance bool
}

// AccountState is the evaluated lifecycle and balance of one account.
type AccountState struct {
	Name       string
	Opened     Date
	Closed     *Date
	Currencies []string
	Booking    string
	Balances   map[string]Decimal
	Positions  []Position
}

// Cost is the normalized subset of a Beancount lot cost that the evaluator
// can use for FIFO inventory matching. Additional cost components remain in
// the source AST and are never silently discarded from source navigation.
type Cost struct {
	Number       Decimal
	Currency     string
	Date         *Date
	Label        string
	LabelPresent bool
	DecimalText  string `json:"-"`
}

// Position tracks units and their optional lot cost.
type Position struct {
	Units    Decimal
	Currency string
	Cost     *Cost
	Span     source.Span
}

// PriceQuote is an exact price-map entry in source order.
type PriceQuote struct {
	Date     Date
	Base     string
	Amount   Decimal
	Currency string
	Span     source.Span
}

// EntryRecord retains evaluated source order for later reports and journal
// views without exposing mutable evaluator internals.
type EntryRecord struct {
	Date      Date
	Directive Directive
	Span      source.Span
	File      string
}

// Evaluation is the result of evaluating an include graph. A result may be
// partial when diagnostics contain errors; snapshot builders publish only
// error-free evaluations.
type Evaluation struct {
	SemanticsProfile   SemanticsProfile `json:"semantics_profile"`
	EvaluationRevision string           `json:"evaluation_revision"`
	ActiveExtensions   []string         `json:"active_extensions"`
	Accounts           map[string]AccountState
	Prices             map[string][]PriceQuote
	Entries            []EntryRecord
	Options            map[string]string
	Diagnostics        []diagnostic.Diagnostic
	Valid              bool
	// EntryPath is the top-level ledger file this evaluation came from. Query
	// directive ids normalize source filenames relative to its directory so a
	// hash does not depend on the checkout location.
	EntryPath string
}

// Evaluate evaluates parsed files in include traversal order. It is pure with
// respect to source files and creates fresh maps for every invocation.
func Evaluate(graph *source.Graph, parsed map[source.FileID]*File, options EvalOptions) *Evaluation {
	return evaluateOrder(graph, parsed, options, sourceOrder(graph, parsed))
}

type directiveItem struct {
	file      *File
	directive Directive
	seq       int
}

func directiveSortOrder(d Directive) int {
	switch d.(type) {
	case Open, *Open:
		return -2
	case Balance, *Balance:
		return -1
	case Document, *Document:
		return 1
	case Close, *Close:
		return 2
	default:
		return 0
	}
}

func (e *evaluator) collectDirectives(fileID source.FileID, parsed map[source.FileID]*File, out *[]directiveItem) {
	e.collectFile(fileID, parsed, out, true)
}

func (e *evaluator) collectFile(fileID source.FileID, parsed map[source.FileID]*File, out *[]directiveItem, followIncludes bool) {
	if e.visited[fileID] {
		return
	}
	file := parsed[fileID]
	if file == nil {
		return
	}
	e.visited[fileID] = true
	directives := file.Directives
	if e.options.SemanticsProfile == V3 {
		directives = e.effectiveMetadata(file)
	}
	for _, directive := range directives {
		if e.options.SemanticsProfile == V3 {
			switch directive.(type) {
			case PushMeta, PopMeta:
				continue
			}
		}
		if include, ok := directive.(Include); ok && e.graph != nil {
			for _, edge := range e.graph.Edges[fileID] {
				if followIncludes && edge.Literal == include.Path {
					e.collectDirectives(edge.To, parsed, out)
				}
			}
			continue
		}
		*out = append(*out, directiveItem{file: file, directive: directive, seq: len(*out)})
	}
}

func evaluateOrder(graph *source.Graph, parsed map[source.FileID]*File, options EvalOptions, order []source.FileID) *Evaluation {
	normalized, err := options.Normalized()
	if err != nil {
		return &Evaluation{Diagnostics: []diagnostic.Diagnostic{diagnostic.New("E-EVAL-OPTION", diagnostic.Error, source.Span{})}}
	}
	options = normalized
	e := &evaluator{
		graph:                    graph,
		result:                   &Evaluation{Accounts: make(map[string]AccountState), Prices: make(map[string][]PriceQuote), Options: make(map[string]string)},
		options:                  options,
		accounts:                 make(map[string]*accountWork),
		pads:                     make(map[string]Pad),
		visited:                  make(map[source.FileID]bool),
		inferredToleranceDefault: make(map[string]Decimal),
	}
	e.options.InferDecimalTolerance = true
	e.toleranceMultiplier, _ = ParseDecimal("0.5")
	if graph != nil {
		e.result.EntryPath = graph.Path(graph.Entry)
	}
	e.result.SemanticsProfile = options.SemanticsProfile
	e.result.EvaluationRevision = options.SemanticsProfile.EvaluationRevision()
	e.result.ActiveExtensions = []string{}
	var items []directiveItem
	if graph != nil && graph.Entry != 0 && options.SemanticsProfile == V3 {
		for _, id := range graph.LoadOrder() {
			e.collectFile(id, parsed, &items, false)
		}
	} else if graph != nil && graph.Entry != 0 {
		e.collectDirectives(graph.Entry, parsed, &items)
	} else {
		for _, fileID := range order {
			e.collectDirectives(fileID, parsed, &items)
		}
	}

	if e.hasErrorsSince(0) {
		e.finish()
		return e.result
	}
	sort.SliceStable(items, func(i, j int) bool {
		d1, d2 := items[i].directive, items[j].directive
		dt1, dt2 := directiveDate(d1), directiveDate(d2)
		hasDate1, hasDate2 := dt1.Valid(), dt2.Valid()
		if !hasDate1 || !hasDate2 {
			if !hasDate1 && !hasDate2 {
				return items[i].seq < items[j].seq
			}
			return !hasDate1
		}
		k1, k2 := dateKey(dt1), dateKey(dt2)
		if k1 != k2 {
			return k1 < k2
		}
		o1, o2 := directiveSortOrder(d1), directiveSortOrder(d2)
		if o1 != o2 {
			return o1 < o2
		}
		if options.SemanticsProfile == V3 {
			if cmp := directiveLine(d1).Cmp(directiveLine(d2)); cmp != 0 {
				return cmp < 0
			}
		}
		return items[i].seq < items[j].seq
	})

	for _, item := range items {
		e.evaluateDirective(item.file, item.directive)
	}
	// Upstream reports a pad that no balance assertion consumes as PadError, an
	// error that invalidates the ledger. Keeping it as a warning would let a
	// ledger that Beancount rejects look valid here.
	for account, pad := range e.pads {
		e.add("E-EVAL-PAD-UNUSED", diagnostic.Error, pad.Span(), e.pathFor(pad.Span()))
		_ = account
	}
	e.finish()
	return e.result
}

// EvaluateFiles is a graph-independent helper for tests and embedders that
// already have deterministic source order.
func EvaluateFiles(files map[source.FileID]*File, order []source.FileID, options EvalOptions) *Evaluation {
	return evaluateOrder(nil, files, options, append([]source.FileID(nil), order...))
}

func sourceOrder(graph *source.Graph, parsed map[source.FileID]*File) []source.FileID {
	if graph != nil && len(graph.Order) != 0 {
		return append([]source.FileID(nil), graph.Order...)
	}
	order := make([]source.FileID, 0, len(parsed))
	for id := range parsed {
		order = append(order, id)
	}
	sort.Slice(order, func(i, j int) bool { return order[i] < order[j] })
	return order
}

type accountWork struct {
	state    AccountState
	lastDate Date
}

type evaluator struct {
	graph                    *source.Graph
	result                   *Evaluation
	options                  EvalOptions
	accounts                 map[string]*accountWork
	pads                     map[string]Pad
	visited                  map[source.FileID]bool
	events                   []balanceEvent
	pending                  []pendingBalance
	inferredToleranceDefault map[string]Decimal
	toleranceMultiplier      Decimal
	inferToleranceFromCost   bool
	bookingSpan              source.Span
	// averageRejectReasons carries the precise AVERAGE rejection text for a
	// posting span so applyPosting can report why booking refused it without
	// changing the atomic no-mutation semantics.
	averageRejectReasons map[source.Span]string
}

type balanceEvent struct {
	account  string
	currency string
	date     Date
	amount   Decimal
	span     source.Span
}

type pendingBalance struct {
	account   string
	currency  string
	date      Date
	expected  Decimal
	tolerance Decimal
	span      source.Span
	path      string
	// entry indexes the recorded entry so the observed difference can be
	// written back onto the directive the source tables read.
	entry int
}

func (e *evaluator) evaluateFile(fileID source.FileID, parsed map[source.FileID]*File) {
	if e.visited[fileID] {
		return
	}
	file := parsed[fileID]
	if file == nil {
		return
	}
	e.visited[fileID] = true
	for _, directive := range file.Directives {
		if include, ok := directive.(Include); ok && e.graph != nil {
			for _, edge := range e.graph.Edges[fileID] {
				if edge.Literal == include.Path {
					e.evaluateFile(edge.To, parsed)
				}
			}
			continue
		}
		e.evaluateDirective(file, directive)
	}
}

// evaluateDirective folds one parsed directive into the evaluation: entry
// bookkeeping first, then the per-type state machine. Options configure
// loading and are retained by the parsed source and the evaluation Options
// map, but Beancount does not expose them in its loaded entry stream;
// isEntryDirective keeps Evaluation.Entries aligned with that stream while
// plugin/tag declarations stay retained for source-preserving diagnostics.
func (e *evaluator) evaluateDirective(file *File, directive Directive) {
	span := directive.Span()
	path := sourcePath(file)
	if isEntryDirective(directive) {
		e.result.Entries = append(e.result.Entries, EntryRecord{Span: span, Directive: directive, File: path, Date: directiveDate(directive)})
	}
	switch d := directive.(type) {
	case Option:
		e.applyOption(d)
	case Plugin:
		// The parser already emits a blocking diagnostic. Plugin code is never
		// executed in this implementation.
		e.add("E-PLUGIN-UNSUPPORTED", diagnostic.Error, span, path)
	case Include, TagDirective, PushMeta, PopMeta, Query, Event, Note, Document, Custom:
		// These directives are source-preserved and consumed by later report
		// layers; they do not mutate account state in the core evaluator.
	case Dialect:
		// Source-only shorthand: the dialect pass replaces it before
		// evaluation. Reaching here means a caller bypassed snapshot's
		// expansion, so warn loudly instead of dropping it silently.
		e.add("W-DIALECT-UNEXPANDED", diagnostic.Warning, span, path)
	case Open:
		e.open(d)
	case Close:
		e.close(d)
	case Commodity:
		// Commodity declarations establish no balance by themselves.
	case Price:
		e.price(d)
	case Pad:
		e.pads[d.Account] = d
	case Balance:
		e.balance(d)
	case *Transaction:
		e.evaluateTransaction(d)
	case Transaction:
		copy := d
		e.evaluateTransaction(&copy)
	default:
		e.add("W-EVAL-UNSUPPORTED", diagnostic.Warning, span, path)
	}
}

// evaluateTransaction books a transaction and folds its postings in.
func (e *evaluator) evaluateTransaction(tx *Transaction) {
	start := len(e.result.Diagnostics)
	var saved map[string]*accountWork
	eventCount := len(e.events)
	if e.options.SemanticsProfile == V3 {
		saved = make(map[string]*accountWork, len(e.accounts))
		for name, account := range e.accounts {
			copy := *account
			copy.state.Positions = append([]Position(nil), account.state.Positions...)
			copy.state.Balances = make(map[string]Decimal, len(account.state.Balances))
			for cur, amount := range account.state.Balances {
				copy.state.Balances[cur] = amount
			}
			saved[name] = &copy
		}
	}
	booked := e.bookTransaction(tx)
	if e.options.SemanticsProfile == V3 && e.hasErrorsSince(start) {
		return
	}
	if e.options.SemanticsProfile == V3 {
		booked.Tolerances = e.transactionTolerances(tx.Postings)
	}
	e.replaceLastEntry(booked)
	e.transaction(booked, tx.Postings)
	if e.options.SemanticsProfile == V3 && e.hasErrorsSince(start) {
		e.accounts = saved
		e.events = e.events[:eventCount]
	} else if e.options.SemanticsProfile == V3 {
		booked.Postings = groupBookedPostings(booked.Postings)
	}
}

func (e *evaluator) hasErrorsSince(index int) bool {
	for _, d := range e.result.Diagnostics[index:] {
		if d.Severity == diagnostic.Error {
			return true
		}
	}
	return false
}

// sourcePath returns the display path of the file a directive came from.
func sourcePath(file *File) string {
	if file != nil && file.Source != nil {
		return file.Source.Path
	}
	return ""
}

// applyOption records one option declaration. Repeated operating_currency
// values accumulate (see appendOperatingCurrency); every other key is
// single-valued and overwrites. The tolerance option also seeds the
// transaction-balancing tolerance after validation.
func (e *evaluator) applyOption(d Option) {
	if strings.EqualFold(d.Key, "operating_currency") {
		e.result.Options[d.Key] = appendOperatingCurrency(e.result.Options[d.Key], d.Value)
	} else {
		e.result.Options[d.Key] = d.Value
	}
	// The name_* options rename the root accounts that every statement and
	// chart classifies against. Upstream validates each value as a root account
	// name; an invalid value is reported instead of silently leaving reports
	// classified against the wrong roots.
	if e.options.SemanticsProfile == V3 && isAccountNameOption(d.Key) {
		if !ValidRootName(d.Value) {
			e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		} else {
			e.activateUTF8AccountTypes(d.Value)
			if !e.accountNamesDistinct() {
				e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
			}
		}
	}
	// account_root_scheme selects the accepted root vocabulary. An unrecognized
	// value is reported rather than silently falling back, because the fallback
	// would reject every localized-rooted account with a misleading account error
	// that points at the accounts instead of at the typo.
	if e.options.SemanticsProfile == V3 && d.Key == AccountRootSchemeOption {
		if scheme, ok := resolveRootScheme(d.Value); ok {
			e.activateLocalizedRoots(scheme)
			if !e.accountNamesDistinct() {
				e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
			}
		} else {
			e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		}
	}
	if e.options.SemanticsProfile == V3 && d.Key == "booking_method" {
		if !validBooking(d.Value) {
			e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		}
		if d.Value == "AVERAGE" {
			e.activateAverage()
		}
	}
	if e.options.SemanticsProfile == V3 {
		switch d.Key {
		case "tolerance_multiplier", "inferred_tolerance_multiplier":
			multiplier, err := ParseDecimal(d.Value)
			if err != nil {
				e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
			} else {
				e.toleranceMultiplier = multiplier
			}
			if d.Key == "inferred_tolerance_multiplier" {
				e.result.Diagnostics = append(e.result.Diagnostics, diagnostic.New("E-EVAL-OPTION", diagnostic.Error, d.Span(), "inferred_tolerance_multiplier was renamed to tolerance_multiplier").WithPath(e.pathFor(d.Span())))
			}
			return
		case "infer_tolerance_from_cost":
			e.inferToleranceFromCost = strings.EqualFold(d.Value, "true")
			return
		}
	}
	if strings.EqualFold(d.Key, "inferred_tolerance_default") {
		parts := strings.Split(d.Value, ":")
		if len(parts) == 2 {
			cur := strings.TrimSpace(parts[0])
			tolStr := strings.TrimSpace(parts[1])
			if tol, err := ParseDecimal(tolStr); err == nil && tol.Sign() >= 0 && cur != "" {
				e.inferredToleranceDefault[cur] = tol
				return
			}
		}
		if e.options.SemanticsProfile == V3 {
			e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		}
		return
	}
	if !strings.EqualFold(d.Key, "tolerance") {
		return
	}
	tolerance, err := ParseDecimal(d.Value)
	switch {
	case err != nil:
		e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
	case tolerance.Sign() < 0:
		e.add("E-EVAL-TOLERANCE", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
	default:
		e.options.DefaultTolerance = tolerance
	}
}

// appendOperatingCurrency joins repeated operating_currency declarations into
// a space-separated list in declaration order, keeping the first-declared
// currency (the ledger's primary operating currency) first and skipping
// duplicates.
func appendOperatingCurrency(existing, value string) string {
	if existing == "" {
		return value
	}
	for _, part := range strings.Fields(existing) {
		if part == value {
			return existing
		}
	}
	return existing + " " + value
}

func isEntryDirective(d Directive) bool {
	switch d.(type) {
	case Option, *Option:
		return false
	default:
		return true
	}
}

func (e *evaluator) replaceLastEntry(d Directive) {
	if d == nil || len(e.result.Entries) == 0 {
		return
	}
	e.result.Entries[len(e.result.Entries)-1].Directive = d
}

// directiveDate returns the date of any directive type for chronological
// ordering; transactions carry it in DirectiveBase so they fall through to
// the default.
func directiveDate(d Directive) Date {
	switch x := d.(type) {
	case Open:
		return x.Date
	case Close:
		return x.Date
	case Commodity:
		return x.Date
	case Balance:
		return x.Date
	case Pad:
		return x.Date
	case Event:
		return x.Date
	case Query:
		return x.Date
	case Price:
		return x.Date
	case Document:
		return x.Date
	case Note:
		return x.Date
	case Custom:
		return x.Date
	case Transaction:
		return x.Date
	case *Transaction:
		return x.Date
	default:
		return Date{}
	}
}

func (e *evaluator) open(d Open) {
	if d.Account == "" {
		e.add("E-EVAL-OPEN", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		return
	}
	// An account whose root is not one of the five configured account types
	// cannot be classified by any statement, so reports would silently drop it.
	// Upstream rejects such a name; reporting it here keeps that contract. The
	// account is still registered so the single root-cause diagnostic is not
	// followed by a cascade of posting-lifecycle errors.
	if e.result.AccountTypes().TypeOf(d.Account) == "" {
		e.add("E-EVAL-ACCOUNT", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
	}
	if existing, ok := e.accounts[d.Account]; ok {
		// Reopening a closed account and opening an already-open account are
		// distinct lifecycle errors with distinct diagnostics.
		if existing.state.Closed != nil {
			e.add("E-EVAL-REOPEN", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		} else {
			e.add("E-EVAL-OPEN", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		}
		return
	}
	booking := d.Booking
	if e.options.SemanticsProfile == V3 {
		if booking == "" {
			booking = e.result.Options["booking_method"]
		}
		if booking == "" {
			booking = "STRICT"
		}
		if !validBooking(booking) {
			e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
			return
		}
	}
	if booking == "AVERAGE" {
		e.activateAverage()
	}
	e.accounts[d.Account] = &accountWork{state: AccountState{Name: d.Account, Opened: d.Date, Currencies: append([]string(nil), d.Currencies...), Booking: booking, Balances: make(map[string]Decimal)}}
}

func (e *evaluator) close(d Close) {
	account, ok := e.accounts[d.Account]
	if !ok || account.state.Closed != nil || !dateAtLeast(d.Date, account.state.Opened) {
		e.add("E-EVAL-CLOSE", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		return
	}
	closed := d.Date
	account.state.Closed = &closed
}

func (e *evaluator) price(d Price) {
	if d.Currency == "" || d.Amount.Currency == "" || d.Amount.Number.Raw == "" {
		e.add("E-EVAL-OPTION", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		return
	}
	quote := PriceQuote{Date: d.Date, Base: d.Currency, Amount: DecimalFromNumber(d.Amount.Number), Currency: d.Amount.Currency, Span: d.Span()}
	e.result.Prices[d.Currency] = append(e.result.Prices[d.Currency], quote)
}

// resolvedPosting is one posting of a transaction with its units fully
// interpolated: amount and currency are the values the balancing and state
// updates must use.
type resolvedPosting struct {
	posting  Posting
	amount   Decimal
	currency string
}

// transaction balances one booked transaction and folds its postings into
// account state. At most one posting may elide its amount (Beancount's
// interpolation); the elided leg is inferred from the imbalance, completed
// in the entry stream itself (see inferElision), and every known leg is then
// applied. A residual imbalance beyond the configured tolerance is reported
// once per transaction.
func (e *evaluator) transaction(tx *Transaction, sourcePostings ...[]Posting) {
	if tx == nil || len(tx.Postings) == 0 {
		if tx != nil {
			e.add("E-EVAL-UNBALANCED", diagnostic.Error, tx.Span(), e.pathFor(tx.Span()))
		}
		return
	}
	known, missing, totals := collectResolvedPostings(tx, e.addContribution)
	if len(missing) > 1 {
		for _, index := range missing {
			posting := tx.Postings[index]
			e.add("E-EVAL-INFER", diagnostic.Error, posting.Span(), e.pathFor(posting.Span()))
		}
	} else if len(missing) == 1 {
		posting := tx.Postings[missing[0]]
		var unbalanced []string
		for _, p := range tx.Postings {
			if p.Units != nil && p.Units.Currency != "" {
				cur := p.Units.Currency
				if tot, ok := totals[cur]; ok && tot.Rat().Sign() != 0 && !contains(unbalanced, cur) {
					unbalanced = append(unbalanced, cur)
				}
			}
		}
		if len(unbalanced) > 1 && (posting.Units == nil || posting.Units.Currency == "") && posting.Cost == nil && posting.Price == nil {
			var newPostings []Posting
			known = nil
			totals = make(map[string]Decimal)
			for _, cur := range unbalanced {
				for _, p := range tx.Postings {
					if p.Units != nil && p.Units.Currency == cur {
						newPostings = append(newPostings, p)
						amt := DecimalFromNumber(p.Units.Number)
						known = append(known, resolvedPosting{posting: p, amount: amt, currency: cur})
						e.addContribution(totals, p, amt, cur)
					}
				}
				tot := totals[cur]
				inferred := tot.Neg()
				balPosting := posting
				u := Amount{Number: numberFromDecimal(inferred), Currency: cur}
				balPosting.Units = &u
				newPostings = append(newPostings, balPosting)
				known = append(known, resolvedPosting{posting: balPosting, amount: inferred, currency: cur})
				e.addContribution(totals, balPosting, inferred, cur)
			}
			tx.Postings = newPostings
		} else {
			if resolved, ok := e.inferElision(tx, missing[0], totals); ok {
				known = append(known, resolved)
				e.addContribution(totals, resolved.posting, resolved.amount, resolved.currency)
			}
		}
	}
	for cur, total := range totals {
		if e.options.SemanticsProfile == V3 {
			postings := tx.Postings
			if len(sourcePostings) > 0 {
				postings = sourcePostings[0]
			}
			tolerances := e.transactionTolerances(postings)
			tol, ok := tolerances[cur]
			if !ok {
				tol = tolerances["*"]
			}
			if !e.options.DefaultTolerance.IsZero() && e.options.DefaultTolerance.Cmp(tol) > 0 {
				tol = e.options.DefaultTolerance
			}
			if !within(total, tol) {
				e.add("E-EVAL-UNBALANCED", diagnostic.Error, tx.Span(), e.pathFor(tx.Span()))
				break
			}
			continue
		}
		tol := e.options.DefaultTolerance
		if defTol, ok := e.inferredToleranceDefault[cur]; ok {
			if tol.IsZero() || defTol.Cmp(tol) > 0 {
				tol = defTol
			}
		} else if defTol, ok := e.inferredToleranceDefault["*"]; ok {
			if tol.IsZero() || defTol.Cmp(tol) > 0 {
				tol = defTol
			}
		}
		if tol.IsZero() && e.options.InferDecimalTolerance {
			tol = inferredToleranceForCurrency(tx.Postings, cur)
		}
		if !within(total, tol) {
			e.add("E-EVAL-UNBALANCED", diagnostic.Error, tx.Span(), e.pathFor(tx.Span()))
			break
		}
	}
	for _, item := range known {
		e.applyPosting(tx.Date, item.posting, item.amount, item.currency)
	}
}

// addContribution folds one posting's amount into the per-currency totals.
type contributionFunc func(totals map[string]Decimal, posting Posting, amount Decimal, currency string)

// collectResolvedPostings partitions the transaction's postings into fully
// specified legs and legs with a missing amount side, accumulating the
// per-currency running totals of the known legs.
func collectResolvedPostings(tx *Transaction, addContribution contributionFunc) (known []resolvedPosting, missing []int, totals map[string]Decimal) {
	totals = make(map[string]Decimal)
	for index, posting := range tx.Postings {
		if posting.Units == nil || posting.Units.Currency == "" || posting.Units.Number.Raw == "" {
			missing = append(missing, index)
			continue
		}
		amount := DecimalFromNumber(posting.Units.Number)
		known = append(known, resolvedPosting{posting: posting, amount: amount, currency: posting.Units.Currency})
		addContribution(totals, posting, amount, posting.Units.Currency)
	}
	return known, missing, totals
}

// inferElision completes the single amount-less posting: it infers the
// currency, computes the balancing amount against the other legs, and writes
// the completed units back into the entry stream. Completing the posting in
// the stream itself (rather than only in local state) keeps every consumer
// that reads Entries - journal rows, query results, report charts - from
// silently skipping the interpolated leg, so a purchase counts both the
// shares bought and the cash that paid for them.
func (e *evaluator) inferElision(tx *Transaction, index int, totals map[string]Decimal) (resolvedPosting, bool) {
	posting := tx.Postings[index]
	currency := e.inferPostingCurrency(posting, totals)
	balanceCurrency, factor, unitsInBalance, ok := e.inferenceTarget(posting, currency, totals)
	if !ok || factor.IsZero() {
		e.add("E-EVAL-INFER", diagnostic.Error, posting.Span(), e.pathFor(posting.Span()))
		return resolvedPosting{}, false
	}
	inferred := divideDecimal(totals[balanceCurrency].Neg(), factor)
	if unitsInBalance {
		// The residual being absorbed lives in balanceCurrency, so the
		// completed units must be denominated there; the account's standing
		// balance may otherwise suggest a different currency entirely.
		currency = balanceCurrency
	}
	units := Amount{Number: numberFromDecimal(inferred), Currency: currency}
	if e.options.SemanticsProfile == V3 {
		units.Number.DecimalText = inferredNumberText(inferred, currency, tx.Postings)
	}
	tx.Postings[index].Units = &units
	return resolvedPosting{posting: tx.Postings[index], amount: inferred, currency: currency}, true
}

// bookTransaction resolves reducing cost specifications against the account's
// existing lots before interpolation and evaluation. Beancount may split one
// source reduction across several matching lots; the booked transaction keeps
// those derived postings tied to the original source span while exposing the
// same normalized view used by holdings and query reports.
func (e *evaluator) bookTransaction(tx *Transaction) *Transaction {
	if tx == nil || len(tx.Postings) == 0 {
		return tx
	}
	// Only a reducing posting (negative units with an explicit cost) reads the
	// working inventory, and that inventory is local to this call, so when no
	// posting reduces nothing can observe its updates. Booking then collapses to
	// the V3 price/acquisition normalization of each posting, which avoids the
	// per-transaction inventory copy entirely.
	if !hasReducingPosting(tx.Postings) {
		booked := *tx
		booked.Postings = make([]Posting, len(tx.Postings))
		v3 := e.options.SemanticsProfile == V3
		for i, posting := range tx.Postings {
			if v3 {
				none := e.accounts[posting.Account] != nil && e.accounts[posting.Account].state.Booking == "NONE"
				posting = bookedPrice(posting)
				if none && posting.Cost != nil && !completeCost(*posting.Cost) {
					e.add("E-EVAL-INFER", diagnostic.Error, posting.Span(), e.pathFor(posting.Span()))
					booked.Postings[i] = posting
					continue
				}
				posting = acquisitionPosting(posting, tx.Date, none)
			}
			booked.Postings[i] = posting
		}
		return &booked
	}
	booked := *tx
	e.bookingSpan = tx.Span()
	booked.Postings = make([]Posting, 0, len(tx.Postings))
	working := &workingInventory{e: e}
	for _, posting := range tx.Postings {
		none := e.options.SemanticsProfile == V3 && e.accounts[posting.Account] != nil && e.accounts[posting.Account].state.Booking == "NONE"
		if e.options.SemanticsProfile == V3 {
			posting = bookedPrice(posting)
			if none && posting.Cost != nil && !completeCost(*posting.Cost) {
				e.add("E-EVAL-INFER", diagnostic.Error, posting.Span(), e.pathFor(posting.Span()))
				booked.Postings = append(booked.Postings, posting)
				continue
			}
			posting = acquisitionPosting(posting, tx.Date, none)
		}
		resolved := e.bookPosting(posting, working)
		booked.Postings = append(booked.Postings, resolved...)
		for _, item := range resolved {
			updateWorkingPositions(working, item, e.options.SemanticsProfile == V3, none)
		}
	}
	return &booked
}

// bookPosting is the inventory-resolution pre-pass for one reducing posting
// (a posting with both units and an explicit cost whose number is negative).
// It matches the reduction against the account's current lots and splits it
// into per-lot legs under the account's booking method. Non-reducing or
// unmatched postings pass through unchanged. When the inventory cannot
// satisfy the reduction it deliberately returns the original posting
// unchanged: applyPosting later attempts the same reduction against the
// authoritative account state and emits E-EVAL-INVENTORY exactly once.
// Reporting in both places produced a duplicate diagnostic for one oversell.
func (e *evaluator) bookPosting(posting Posting, working *workingInventory) []Posting {
	if !isReducingPosting(posting) {
		return []Posting{posting}
	}
	amount := DecimalFromNumber(posting.Units.Number)
	account := e.accounts[posting.Account]
	if account == nil || strings.EqualFold(account.state.Booking, "NONE") {
		return []Posting{posting}
	}
	constraints := deriveCostConstraints(*posting.Cost)
	ordered := orderBookingMatches(bookingMatches(working.get(posting.Account), posting.Units.Currency, constraints), account.state.Booking)
	if len(ordered) == 0 {
		if e.options.SemanticsProfile == V3 {
			reason := ""
			if strings.EqualFold(account.state.Booking, "AVERAGE") {
				reason = averageRejectEmptyInventory
				if constraints.number != nil {
					reason = averageRejectExplicitCost
				}
			}
			e.bookingFailure("E-EVAL-INVENTORY", reason, posting.Span())
			return []Posting{posting}
		}
		if strings.EqualFold(account.state.Booking, "AVERAGE") {
			reason := averageRejectEmptyInventory
			if constraints.number != nil {
				reason = averageRejectExplicitCost
			}
			return []Posting{e.rejectAverageReduction(posting, reason)}
		}
		return []Posting{posting}
	}
	requested := amount.Neg()
	var allocations []Position
	switch {
	case isOrderedBooking(account.state.Booking):
		allocations = allocateOrderedReduction(ordered, requested)
	case strings.EqualFold(account.state.Booking, "AVERAGE"):
		result := e.bookAverageReduction(posting, ordered, requested, constraints)
		if e.options.SemanticsProfile == V3 {
			total := Zero()
			for _, lot := range ordered {
				total = total.Add(lot.Units)
			}
			if total.Cmp(requested) < 0 || result[0].averageRejected {
				e.bookingFailure("E-EVAL-INVENTORY", e.averageRejectReason(posting), posting.Span())
			}
		}
		return result
	case e.options.SemanticsProfile == V3 && account.state.Booking == "STRICT_WITH_SIZE":
		allocations = allocateExactReduction(ordered, requested)
		if allocations == nil {
			for _, lot := range orderBookingMatches(ordered, "FIFO") {
				if lot.Units.Equal(requested) {
					allocations = []Position{lot}
					break
				}
			}
		}
	default:
		allocations = allocateExactReduction(ordered, requested)
	}
	if allocations == nil {
		if e.options.SemanticsProfile == V3 {
			total := Zero()
			for _, lot := range ordered {
				total = total.Add(lot.Units)
			}
			if total.Cmp(requested) >= 0 || ((account.state.Booking == "STRICT" || account.state.Booking == "STRICT_WITH_SIZE") && len(ordered) > 1) {
				e.bookingFailure("E-EVAL-INVENTORY", "cost reduction is ambiguous; select a lot or declare an explicit booking method", posting.Span())
			} else {
				e.bookingFailure("E-EVAL-INVENTORY", "", posting.Span())
			}
		}
		return []Posting{posting}
	}
	return allocationPostings(posting, allocations)
}

func (e *evaluator) bookingFailure(code, message string, posting source.Span) {
	span := e.bookingSpan
	if span.StartLine == 0 {
		span = posting
	}
	d := diagnostic.New(code, diagnostic.Error, span, message).WithPath(e.pathFor(span))
	if span != posting {
		d.Related = []diagnostic.Related{{Span: posting, Message: "inventory posting"}}
	}
	e.result.Diagnostics = append(e.result.Diagnostics, d)
}

// hasReducingPosting reports whether any posting of a transaction needs
// inventory booking. Both V3 booking steps (bookedPrice, acquisitionPosting)
// preserve the cost presence and the units sign that isReducingPosting tests,
// so scanning the source postings decides the same question as scanning the
// normalized ones.
func hasReducingPosting(postings []Posting) bool {
	for _, posting := range postings {
		if isReducingPosting(posting) {
			return true
		}
	}
	return false
}

// isReducingPosting reports whether the posting is a negative-amount posting
// with the units and explicit cost inventory booking requires.
func isReducingPosting(posting Posting) bool {
	if posting.Cost == nil || posting.Units == nil || posting.Units.Currency == "" || posting.Units.Number.Raw == "" {
		return false
	}
	return DecimalFromNumber(posting.Units.Number).Sign() < 0
}

// isOrderedBooking reports whether the method consumes lots in a fixed order.
func isOrderedBooking(booking string) bool {
	switch strings.ToLower(booking) {
	case "fifo", "lifo", "hifo":
		return true
	default:
		return false
	}
}

// bookingMatches selects the positive lots of one currency whose cost
// satisfies the reduction's cost constraints.
func bookingMatches(positions []Position, currency string, constraints costConstraints) []Position {
	matches := make([]Position, 0)
	for _, position := range positions {
		if position.Units.Sign() <= 0 || position.Currency != currency || position.Cost == nil {
			continue
		}
		if costMatchesPosition(constraints, *position.Cost) {
			matches = append(matches, position)
		}
	}
	return matches
}

// allocateOrderedReduction serves FIFO/LIFO/HIFO bookings: lots are consumed
// in method order until the reduction is covered. A shortfall returns nil so
// the caller can leave the posting to applyPosting's single diagnostic.
func allocateOrderedReduction(ordered []Position, requested Decimal) []Position {
	remaining := requested
	allocations := make([]Position, 0, len(ordered))
	for _, match := range ordered {
		if remaining.IsZero() {
			break
		}
		units := match.Units
		if units.Cmp(remaining) > 0 {
			units = remaining
		}
		match.Units = units
		allocations = append(allocations, match)
		remaining = remaining.Sub(units)
	}
	if !remaining.IsZero() {
		return nil
	}
	return allocations
}

// allocateExactReduction serves STRICT (and unknown) bookings: the full
// reduction must land on the matching lots — all of them together, or the
// single oversized lot trimmed to size. Anything else is a shortfall (nil).
func allocateExactReduction(ordered []Position, requested Decimal) []Position {
	total := Zero()
	for _, match := range ordered {
		total = total.Add(match.Units)
	}
	if total.Equal(requested) {
		return ordered
	}
	if len(ordered) != 1 || ordered[0].Units.Cmp(requested) < 0 {
		return nil
	}
	match := ordered[0]
	match.Units = requested
	return []Position{match}
}

// allocationPostings renders the per-lot allocations back as postings tied to
// the original source span: negated per-lot units plus the lot's cost.
func allocationPostings(posting Posting, allocations []Position) []Posting {
	resolved := make([]Posting, 0, len(allocations))
	for _, allocation := range allocations {
		item := posting
		units := *posting.Units
		units.Number = numberFromDecimal(allocation.Units.Neg())

		item.Units = &units
		cost := costSpecFromCost(*allocation.Cost, posting.Cost)
		item.Cost = &cost
		resolved = append(resolved, item)
	}
	return resolved
}

// bookAverageReduction implements Beancount's Booking.AVERAGE (which v3 defines
// but leaves disabled, returning "AVERAGE method is not supported"). It is the
// first working implementation, per ADR-0042. Matching lots are merged lazily
// at reduction time into a single weighted-average lot (date = earliest
// contributing lot, label cleared), then the reduction is applied to that lot.
// The merge is encoded as multiple legs so both the working-copy and
// authoritative applyPosting paths consume it through the normal
// costMatchesPosition logic without special-casing: legs that remove each old
// lot (flagged "M", mirroring Beancount's FLAG_MERGING), one leg that refills
// the merged lot, and the reduction leg. The remove and refill legs carry the
// same total cost value in opposite directions, so transaction balancing is
// unaffected. Reductions with an explicit cost and cross-cost-currency merges
// are converted to an internal rejected leg. applyPosting then emits
// E-EVAL-INVENTORY exactly once without mutating inventory, consistent with
// how the other booking methods signal failure (no duplicate diagnostic).
func (e *evaluator) bookAverageReduction(posting Posting, matches []Position, requested Decimal, constraints costConstraints) []Posting {
	if constraints.number != nil {
		// AVERAGE's contract is that the engine owns the cost; an explicit
		// reduction cost is rejected. applyPosting reports it once.
		return []Posting{e.rejectAverageReduction(posting, averageRejectExplicitCost)}
	}
	if len(matches) == 0 {
		return []Posting{posting}
	}
	costCurrency := matches[0].Cost.Currency
	for _, match := range matches[1:] {
		if match.Cost.Currency != costCurrency {
			// Cross-cost-currency lots cannot be averaged together.
			return []Posting{e.rejectAverageReduction(posting, averageRejectMixedCurrency)}
		}
	}
	totalUnits := Zero()
	totalCostValue := Zero()
	var earliest *Date
	for _, match := range matches {
		totalUnits = totalUnits.Add(match.Units)
		totalCostValue = totalCostValue.Add(match.Units.Mul(match.Cost.Number))
		if match.Cost.Date != nil && (earliest == nil || dateKey(*match.Cost.Date) < dateKey(*earliest)) {
			d := *match.Cost.Date
			earliest = &d
		}
	}
	if totalUnits.IsZero() {
		return []Posting{posting}
	}
	avgCost := Cost{
		Number:   totalCostValue.Quo(totalUnits),
		Currency: costCurrency,
		Date:     earliest,
		Label:    "",
	}
	legs := make([]Posting, 0, len(matches)+2)
	// 1. Remove each matching old lot at its own cost.
	for _, match := range matches {
		item := posting
		units := *posting.Units
		units.Number = numberFromDecimal(match.Units.Neg())
		item.Units = &units
		cost := costSpecFromCost(*match.Cost, posting.Cost)
		item.Cost = &cost
		item.Flag = flagMerging
		legs = append(legs, item)
	}
	// 2. Refill the merged lot at the weighted-average cost.
	refill := posting
	refillUnits := *posting.Units
	refillUnits.Number = numberFromDecimal(totalUnits)
	refill.Units = &refillUnits
	refillCost := costSpecFromCost(avgCost, posting.Cost)
	refill.Cost = &refillCost
	refill.Flag = flagMerging
	legs = append(legs, refill)
	// 3. Apply the reduction against the merged lot.
	reduction := posting
	reductionUnits := *posting.Units
	reductionUnits.Number = numberFromDecimal(requested.Neg())
	reduction.Units = &reductionUnits
	reductionCost := costSpecFromCost(avgCost, posting.Cost)
	reduction.Cost = &reductionCost
	legs = append(legs, reduction)
	return legs
}

// rejectAverageReduction marks a posting as a refused AVERAGE reduction and
// records the specific reason for the single diagnostic applyPosting emits.
func (e *evaluator) rejectAverageReduction(posting Posting, reason string) Posting {
	if reason != "" {
		if e.averageRejectReasons == nil {
			e.averageRejectReasons = make(map[source.Span]string)
		}
		e.averageRejectReasons[posting.Span()] = reason
	}
	posting.averageRejected = true
	return posting
}

// averageRejectReason returns the recorded AVERAGE refusal text for a posting
// span, or "" when the default E-EVAL-INVENTORY message applies.
func (e *evaluator) averageRejectReason(posting Posting) string {
	if e.averageRejectReasons == nil {
		return ""
	}
	return e.averageRejectReasons[posting.Span()]
}

type costConstraints struct {
	number       *Decimal
	currency     string
	date         *Date
	label        string
	labelExact   bool
	labelPresent bool
}

func deriveCostConstraints(spec CostSpec) costConstraints {
	constraints := costConstraints{}
	for _, value := range spec.Components {
		switch value.Kind {
		case ValueAmount:
			number := DecimalFromNumber(value.Amount.Number)
			constraints.number = &number
			constraints.currency = value.Amount.Currency
		case ValueCurrency:
			if constraints.currency == "" {
				constraints.currency = value.String
			}
		case ValueDate:
			date := value.Date
			constraints.date = &date
		case ValueString:
			constraints.label = value.String
		}
	}
	return constraints
}

// costMatchesPosition reports whether a lot's cost satisfies the booking
// constraints; nil constraints are wildcards per beancount's exact-match
// semantics.
func costMatchesPosition(constraints costConstraints, cost Cost) bool {
	if constraints.number != nil && cost.Number.Cmp(*constraints.number) != 0 {
		return false
	}
	if constraints.currency != "" && cost.Currency != constraints.currency {
		return false
	}
	if constraints.date != nil && (cost.Date == nil || dateKey(*cost.Date) != dateKey(*constraints.date)) {
		return false
	}
	if (constraints.label != "" || constraints.labelExact) && cost.Label != constraints.label {
		return false
	}
	if constraints.labelExact && constraints.labelPresent != cost.LabelPresent {
		return false
	}
	return true
}

// orderBookingMatches sorts candidate lots per the account's booking
// method — FIFO ascending and LIFO descending by lot date.
func orderBookingMatches(matches []Position, booking string) []Position {
	ordered := append([]Position(nil), matches...)
	if strings.EqualFold(booking, "FIFO") || strings.EqualFold(booking, "LIFO") {
		sort.SliceStable(ordered, func(i, j int) bool {
			left, right := ordered[i].Cost, ordered[j].Cost
			if left == nil || right == nil || left.Date == nil || right.Date == nil {
				return false
			}
			if strings.EqualFold(booking, "LIFO") {
				return dateKey(*left.Date) > dateKey(*right.Date)
			}
			return dateKey(*left.Date) < dateKey(*right.Date)
		})
	}
	if strings.EqualFold(booking, "HIFO") {
		sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Cost.Number.Cmp(ordered[j].Cost.Number) > 0 })
	}
	return ordered
}

func numberFromDecimal(value Decimal) Number {
	raw := value.String()
	rat := value.Rat()
	return Number{Raw: raw, Rat: rat, DecimalText: value.text()}
}

func costSpecFromCost(cost Cost, original *CostSpec) CostSpec {
	spec := CostSpec{}
	if original != nil {
		spec = *original
		spec.Total = false
		spec.Components = nil
	}
	amount := Amount{Number: numberFromDecimal(cost.Number), Currency: cost.Currency}
	if text, err := ParseDecimal(cost.DecimalText); err == nil && text.Equal(cost.Number) {
		amount.Number.DecimalText = cost.DecimalText
	}
	spec.Components = append(spec.Components, Value{Kind: ValueAmount, Raw: amount.Number.Raw + " " + amount.Currency, Amount: amount})
	if cost.Date != nil {
		spec.Components = append(spec.Components, Value{Kind: ValueDate, Raw: cost.Date.Raw, Date: *cost.Date})
	}
	if cost.Label != "" || cost.LabelPresent {
		spec.Components = append(spec.Components, Value{Kind: ValueString, Raw: cost.Label, String: cost.Label})
	}
	raw := amount.Number.Raw + " " + amount.Currency
	if cost.Date != nil {
		dateText := cost.Date.Raw
		if dateText == "" {
			dateText = cost.Date.String()
		}
		raw += ", " + dateText
	}
	if cost.Label != "" || cost.LabelPresent {
		raw += ", " + fmt.Sprintf("%q", cost.Label)
	}
	spec.Raw = "{" + raw + "}"
	return spec
}

// workingInventory lazily copies the positions of accounts that booking
// actually consults, so transactions with no inventory-relevant posting skip
// allocation entirely and the rest copy each touched account at most once.
type workingInventory struct {
	e     *evaluator
	items map[string][]Position
}

func (w *workingInventory) get(account string) []Position {
	if positions, ok := w.items[account]; ok {
		return positions
	}
	if w.items == nil {
		w.items = make(map[string][]Position)
	}
	var positions []Position
	if state := w.e.accounts[account]; state != nil {
		positions = append([]Position(nil), state.state.Positions...)
	}
	w.items[account] = positions
	return positions
}

func (w *workingInventory) set(account string, positions []Position) {
	if w.items == nil {
		w.items = make(map[string][]Position)
	}
	w.items[account] = positions
}

// updateWorkingPositions folds an interpolated posting into the per-account
// working inventory used by balance assertions. Additions append a lot at the
// recorded cost; reductions consume matching lots in order without going
// negative — the booking step has already decided the authoritative
// matching, so this only tracks quantities.
func updateWorkingPositions(working *workingInventory, posting Posting, merge ...bool) {
	if posting.averageRejected {
		return
	}
	if posting.Units == nil || posting.Units.Currency == "" || posting.Units.Number.Raw == "" || posting.Cost == nil {
		return
	}
	cost, ok := normalizeCost(*posting.Cost)
	if !ok {
		return
	}
	amount := DecimalFromNumber(posting.Units.Number)
	positions := working.get(posting.Account)
	if amount.Sign() > 0 || (len(merge) > 1 && merge[1]) {
		added := Position{Units: amount, Currency: posting.Units.Currency, Cost: &cost}
		if len(merge) > 0 && merge[0] {
			working.set(posting.Account, appendOrMergeLot(positions, added))
		} else {
			working.set(posting.Account, append(positions, added))
		}
		return
	}
	remaining := amount.Neg()
	for index := 0; index < len(positions) && remaining.Sign() > 0; {
		position := &positions[index]
		if position.Currency != posting.Units.Currency || position.Cost == nil || !costMatchesPosition(costConstraints{number: &cost.Number, currency: cost.Currency, date: cost.Date, label: cost.Label, labelExact: len(merge) > 0 && merge[0], labelPresent: cost.LabelPresent}, *position.Cost) {
			index++
			continue
		}
		consumed := position.Units
		if consumed.Cmp(remaining) > 0 {
			consumed = remaining
		}
		position.Units = position.Units.Sub(consumed)
		remaining = remaining.Sub(consumed)
		if position.Units.IsZero() {
			positions = append(positions[:index], positions[index+1:]...)
			continue
		}
		index++
	}
	working.set(posting.Account, positions)
}

// addContribution records the value a posting contributes to transaction
// balancing. Costed and priced inventory is balanced in its cost/price
// currency; the lot's unit currency remains in account state but is not a
// second unconvertible balancing leg.
func (e *evaluator) addContribution(totals map[string]Decimal, posting Posting, amount Decimal, unitsCurrency string) {
	if e.options.SemanticsProfile == V3 && posting.Cost != nil && completeCost(*posting.Cost) {
		if cost, ok := normalizeCost(*posting.Cost); ok {
			value := amount.Mul(cost.Number)
			if posting.Cost.Total {
				value = signedTotal(amount, cost.Number)
			}
			totals[cost.Currency] = decimalAdd(totals[cost.Currency], value)
			return
		}
	}
	currency, value, ok := balancingContribution(posting, amount, unitsCurrency)
	if !ok || currency == "" {
		currency, value = unitsCurrency, amount
	}
	totals[currency] = decimalAdd(totals[currency], value)
}

// balancingContribution returns the posting's balancing weight. Cost takes
// precedence over price: when a posting carries both — the shape every lot
// reduction like `-2200 SHARES {} @ 21.46 CNY` takes — Beancount balances it at
// the cost of the lots removed and treats the price as reporting information
// only. Weighting such a posting at its price instead silently moved the whole
// realized gain out of the inferred residual posting.
func balancingContribution(posting Posting, amount Decimal, unitsCurrency string) (string, Decimal, bool) {
	if posting.Cost != nil {
		if cost, ok := normalizeCost(*posting.Cost); ok && cost.Currency != "" && !cost.Number.IsZero() {
			if posting.Cost.Total {
				return cost.Currency, signedTotal(amount, cost.Number), true
			}
			return cost.Currency, amount.Mul(cost.Number), true
		}
	}
	if posting.Price != nil && posting.Price.Amount.Currency != "" && posting.Price.Amount.Number.Raw != "" {
		price := DecimalFromNumber(posting.Price.Amount.Number)
		if posting.Price.Total {
			if amount.IsZero() && posting.Price.PerUnit != nil {
				return posting.Price.Amount.Currency, amount, true
			}
			return posting.Price.Amount.Currency, signedTotal(amount, price), true
		}
		return posting.Price.Amount.Currency, amount.Mul(price), true
	}
	return unitsCurrency, amount, unitsCurrency != ""
}

func signedTotal(units, total Decimal) Decimal {
	if units.Sign() < 0 {
		return total.Neg()
	}
	return total
}

func divideDecimal(left, right Decimal) Decimal {
	if right.IsZero() {
		return Zero()
	}
	return NewDecimal(new(big.Rat).Quo(left.Rat(), right.Rat()))
}

// inferPostingCurrency resolves a posting's effective currency for balance
// totals: explicit units win, then the cost currency, then the price.
func (e *evaluator) inferPostingCurrency(posting Posting, totals map[string]Decimal) string {
	if posting.Units != nil && posting.Units.Currency != "" {
		return posting.Units.Currency
	}
	if account := e.accounts[posting.Account]; account != nil {
		if len(account.state.Currencies) == 1 {
			return account.state.Currencies[0]
		}
		if len(account.state.Balances) == 1 {
			for currency := range account.state.Balances {
				return currency
			}
		}
	}
	if len(totals) == 1 {
		for currency := range totals {
			return currency
		}
	}
	return ""
}

// inferenceTarget picks the currency an amount-less posting converts into
// and the conversion factor: an explicit price first, then the cost, then the
// posting's own units currency when it already has a balance, and finally a
// sole existing total. unitsInBalance reports that the balancing amount
// itself is denominated in the target currency (the last two branches), so
// the completed posting's units carry that currency — not merely the
// account's standing-balance currency, which a multi-currency account may
// have picked up from an earlier transaction. False means the posting cannot
// be inferred.
func (e *evaluator) inferenceTarget(posting Posting, unitsCurrency string, totals map[string]Decimal) (string, Decimal, bool, bool) {
	if posting.Price != nil && posting.Price.Amount.Currency != "" && posting.Price.Amount.Number.Raw != "" {
		factor := DecimalFromNumber(posting.Price.Amount.Number)
		if posting.Price.Total {
			factor = NewDecimal(big.NewRat(1, 1))
		}
		return posting.Price.Amount.Currency, factor, false, true
	}
	if posting.Cost != nil {
		if cost, ok := normalizeCost(*posting.Cost); ok && cost.Currency != "" && !cost.Number.IsZero() {
			factor := cost.Number
			if posting.Cost.Total {
				factor = NewDecimal(big.NewRat(1, 1))
			}
			return cost.Currency, factor, false, true
		}
	}
	if unitsCurrency != "" {
		if _, ok := totals[unitsCurrency]; ok {
			return unitsCurrency, NewDecimal(big.NewRat(1, 1)), true, true
		}
	}
	if len(totals) == 1 {
		for currency := range totals {
			return currency, NewDecimal(big.NewRat(1, 1)), true, true
		}
	}
	return "", Zero(), false, false
}

// applyPosting folds one fully-interpolated posting into the authoritative
// account state: lifecycle checks, balance totals, and inventory movement.
// The lifecycle and currency checks are advisory (only inventory exhaustion
// and rejected average reductions are hard failures here).
func (e *evaluator) applyPosting(date Date, posting Posting, amount Decimal, currency string) {
	account, ok := e.accounts[posting.Account]
	if !ok || !dateAtLeast(date, account.state.Opened) || (account.state.Closed != nil && !dateBefore(date, *account.state.Closed)) {
		e.add("E-EVAL-POSTING", diagnostic.Error, posting.Span(), e.pathFor(posting.Span()))
		return
	}
	if posting.averageRejected {
		e.addInventoryError(posting.Span(), e.averageRejectReason(posting))
		return
	}
	if len(account.state.Currencies) != 0 && !contains(account.state.Currencies, currency) {
		e.add("E-EVAL-CURRENCY", diagnostic.Error, posting.Span(), e.pathFor(posting.Span()))
	}
	// Entries are evaluated in deterministic source/include order. Beancount
	// permits that source order to differ from chronological order (the core
	// sorts entries by date before applying state), so a posting date that moves
	// backwards in the source must not be reported as a lifecycle failure.
	if !account.lastDate.Valid() || dateAtLeast(date, account.lastDate) {
		account.lastDate = date
	}
	account.state.Balances[currency] = decimalAdd(account.state.Balances[currency], amount)
	e.events = append(e.events, balanceEvent{account: posting.Account, currency: currency, date: date, amount: amount, span: posting.Span()})
	if posting.Cost == nil {
		return
	}
	cost, ok := normalizeCost(*posting.Cost)
	if !ok {
		return
	}
	e.applyInventory(date, posting, account, amount, currency, cost)
}

// PostingWeight values one posting in its quote currency the way BeanQuery's
// weight column does: units x lot cost when costed, units x price (or the
// @@ total, signed by the units) when priced, plain units otherwise. It is
// the honest per-posting value when no conversion quote exists.
func PostingWeight(posting Posting) Decimal {
	units := DecimalFromNumber(posting.Units.Number)
	if posting.Cost != nil {
		if cost, ok := normalizeCost(*posting.Cost); ok && cost.Currency != "" {
			return NewDecimal(new(big.Rat).Mul(units.Rat(), cost.Number.Rat()))
		}
	}
	if posting.Price != nil && posting.Price.Amount.Currency != "" {
		total := DecimalFromNumber(posting.Price.Amount.Number)
		if posting.Price.Total {
			if units.IsZero() && posting.Price.PerUnit != nil {
				return units
			}
			if units.Rat().Sign() < 0 {
				return NewDecimal(new(big.Rat).Neg(total.Rat()))
			}
			return total
		}
		return NewDecimal(new(big.Rat).Mul(units.Rat(), total.Rat()))
	}
	return units
}

// applyInventory moves the posting's cost-basis inventory: acquisitions
// append a lot; reductions consume matching lots and report E-EVAL-INVENTORY
// when the inventory cannot cover the full amount.
func (e *evaluator) applyInventory(date Date, posting Posting, account *accountWork, amount Decimal, currency string, cost Cost) {
	if amount.Sign() >= 0 || (e.options.SemanticsProfile == V3 && account.state.Booking == "NONE") {
		added := Position{Units: amount, Currency: currency, Cost: &cost, Span: posting.Span()}
		if e.options.SemanticsProfile == V3 {
			account.state.Positions = appendOrMergeLot(account.state.Positions, added)
		} else {
			account.state.Positions = append(account.state.Positions, added)
		}
		return
	}
	remaining := consumePositions(&account.state.Positions, amount.Neg(), currency, costConstraints{number: &cost.Number, currency: cost.Currency, date: cost.Date, label: cost.Label, labelExact: e.options.SemanticsProfile == V3, labelPresent: cost.LabelPresent})
	if remaining.Sign() > 0 {
		e.addInventoryError(posting.Span(), e.averageRejectReason(posting))
	}
}

// consumePositions removes up to requested units of one currency from the
// lots whose cost matches the constraints, deleting emptied lots. It returns
// the part of the request the inventory could not cover.
func consumePositions(positions *[]Position, requested Decimal, currency string, constraints costConstraints) Decimal {
	list := *positions
	remaining := requested
	for i := 0; i < len(list) && remaining.Sign() > 0; {
		position := &list[i]
		if position.Currency != currency || position.Cost == nil || !costMatchesPosition(constraints, *position.Cost) {
			i++
			continue
		}
		consumed := position.Units
		if consumed.Cmp(remaining) > 0 {
			consumed = remaining
		}
		position.Units = position.Units.Sub(consumed)
		remaining = remaining.Sub(consumed)
		if position.Units.IsZero() {
			list = append(list[:i], list[i+1:]...)
			continue
		}
		i++
	}
	*positions = list
	return remaining
}

// balance evaluates a balance directive against the working inventory: the
// expected amount is compared with the accumulated positions of that
// currency within tolerance, and a mismatch or unusable amount is an error.
func (e *evaluator) balance(d Balance) {
	currency := d.Amount.Currency
	if currency == "" || d.Amount.Number.Raw == "" {
		e.add("E-EVAL-BALANCE", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
		return
	}
	if account, ok := e.accounts[d.Account]; ok {
		if pad, hasPad := e.pads[d.Account]; hasPad {
			// A pad is only consumed when it actually inserts a padding
			// entry. Upstream keeps reporting the pad as unused when the
			// assertion already matched, so leave it active for a later
			// assertion and let the unused-pad error fire otherwise.
			if e.applyPad(d, pad, account) {
				delete(e.pads, d.Account)
			}
		}
	}
	tolerance := e.options.DefaultTolerance
	if e.options.SemanticsProfile == V3 {
		tolerance = decimalQuantum(d.Amount.Number).Mul(e.toleranceMultiplier).Mul(NewDecimal(big.NewRat(2, 1)))
		if d.Tolerance != nil {
			tolerance = DecimalFromNumber(*d.Tolerance)
		}
		if tolerance.Sign() < 0 {
			e.add("E-EVAL-TOLERANCE", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
			return
		}
		e.pending = append(e.pending, e.pendingBalanceFor(d, currency, tolerance))
		return
	}
	if d.Tolerance != nil {
		tolerance = DecimalFromNumber(*d.Tolerance)
		if tolerance.Sign() < 0 {
			e.add("E-EVAL-TOLERANCE", diagnostic.Error, d.Span(), e.pathFor(d.Span()))
			return
		}
	} else {
		if defTol, ok := e.inferredToleranceDefault[currency]; ok {
			if tolerance.IsZero() || defTol.Cmp(tolerance) > 0 {
				tolerance = defTol
			}
		} else if defTol, ok := e.inferredToleranceDefault["*"]; ok {
			if tolerance.IsZero() || defTol.Cmp(tolerance) > 0 {
				tolerance = defTol
			}
		}
	}
	if tolerance.IsZero() && e.options.InferDecimalTolerance {
		tolerance = inferredToleranceForCurrency([]Posting{{Units: &d.Amount}}, currency)
	}
	e.pending = append(e.pending, e.pendingBalanceFor(d, currency, tolerance))
}

func (e *evaluator) pendingBalanceFor(d Balance, currency string, tolerance Decimal) pendingBalance {
	pending := pendingBalance{account: d.Account, currency: currency, date: d.Date, expected: DecimalFromNumber(d.Amount.Number), tolerance: tolerance, span: d.Span(), path: e.pathFor(d.Span()), entry: -1}
	for i := len(e.result.Entries) - 1; i >= 0; i-- {
		if _, ok := e.result.Entries[i].Directive.(Balance); ok {
			pending.entry = i
			break
		}
	}
	return pending
}

// newAmount builds an exact amount whose source spelling and rational agree,
// so downstream tolerances and text output stay consistent.
func newAmount(value Decimal, currency string) *Amount {
	text := value.String()
	number, _ := ParseDecimal(text)
	return &Amount{Number: Number{Raw: text, Rat: number.Rat(), DecimalText: text}, Currency: currency}
}

// observeBalance records the assertion's actual difference on the recorded
// directive so the balance source table can report the discrepancy column.
func (e *evaluator) observeBalance(pending pendingBalance, actual Decimal) {
	if pending.entry < 0 || pending.entry >= len(e.result.Entries) {
		return
	}
	record := &e.result.Entries[pending.entry]
	directive, ok := record.Directive.(Balance)
	if !ok {
		return
	}
	difference := actual.Sub(pending.expected)
	if difference.IsZero() {
		directive.DiffAmount = nil
	} else {
		directive.DiffAmount = newAmount(difference, directive.Amount.Currency)
	}
	record.Directive = directive
}

func (e *evaluator) applyPad(balance Balance, pad Pad, target *accountWork) bool {
	sourceAccount, ok := e.accounts[pad.SourceAccount]
	if !ok || sourceAccount.state.Closed != nil {
		e.add("E-EVAL-PAD", diagnostic.Error, pad.Span(), e.pathFor(pad.Span()))
		return false
	}
	currency := balance.Amount.Currency
	expected := DecimalFromNumber(balance.Amount.Number)
	actual := target.state.Balances[currency]
	difference := expected.Sub(actual)
	if difference.IsZero() {
		return false
	}
	target.state.Balances[currency] = decimalAdd(target.state.Balances[currency], difference)
	sourceAccount.state.Balances[currency] = decimalAdd(sourceAccount.state.Balances[currency], difference.Neg())
	// The pad adjustment is a synthetic entry dated at the pad directive's date,
	// not at the balance assertion that consumes it. Booking the events at the
	// balance date would make them same-day with the assertion and therefore
	// excluded by eventBeforeBalance, so a pad that brings the account to the
	// expected balance would incorrectly fail the assertion.
	e.events = append(e.events,
		balanceEvent{account: balance.Account, currency: currency, date: pad.Date, amount: difference, span: pad.Span()},
		balanceEvent{account: pad.SourceAccount, currency: currency, date: pad.Date, amount: difference.Neg(), span: pad.Span()},
	)
	diffAmt := numberFromDecimal(difference)
	negDiffAmt := numberFromDecimal(difference.Neg())
	// The narration quotes the difference with the assertion's quantum, so a
	// whole-number difference still prints with the declared precision.
	narration := fmt.Sprintf("(Padding inserted for Balance of %s %s for difference %s %s)",
		balance.Amount.Number.Raw, currency, quantizedDiffText(difference, balance.Amount.Number.Raw), currency)
	syntheticTx := &Transaction{
		DirectiveBase: DirectiveBase{At: pad.Span()},
		Date:          pad.Date,
		Flag:          "P",
		Narration:     narration,
		Postings: []Posting{
			{Account: balance.Account, Units: &Amount{Number: diffAmt, Currency: currency, At: pad.Span()}, At: pad.Span(), SourceMetadata: PostingSourceMetadata{Present: true, File: e.pathFor(balance.Span()), Line: balance.Span().StartLine}},
			{Account: pad.SourceAccount, Units: &Amount{Number: negDiffAmt, Currency: currency, At: pad.Span()}, At: pad.Span(), SourceMetadata: PostingSourceMetadata{Present: true, File: e.pathFor(balance.Span()), Line: balance.Span().StartLine}},
		},
	}
	if e.options.SemanticsProfile == V3 {
		syntheticTx.Meta = append([]Metadata(nil), pad.Meta...)
		for i := range syntheticTx.Postings {
			syntheticTx.Postings[i].Meta = append([]Metadata(nil), balance.Meta...)
		}
	}
	syntheticRec := EntryRecord{
		Span:      pad.Span(),
		Directive: syntheticTx,
		File:      e.pathFor(pad.Span()),
		Date:      pad.Date,
	}
	inserted := false
	for i, rec := range e.result.Entries {
		if p, ok := rec.Directive.(Pad); ok && p.Account == pad.Account && p.SourceAccount == pad.SourceAccount && dateKey(p.Date) == dateKey(pad.Date) {
			e.result.Entries = append(e.result.Entries[:i+1], append([]EntryRecord{syntheticRec}, e.result.Entries[i+1:]...)...)
			inserted = true
			break
		}
	}
	if !inserted {
		e.result.Entries = append(e.result.Entries, syntheticRec)
	}
	return true
}

// finish closes out evaluation: each deferred balance assertion is replayed
// against the pad adjustments recorded before it (within tolerance) and its
// account's lifecycle window, then the final account states are snapshotted.
func (e *evaluator) finish() {
	for _, pending := range e.pending {
		account, ok := e.accounts[pending.account]
		if !ok || !dateAtLeast(pending.date, account.state.Opened) || (account.state.Closed != nil && !dateBefore(pending.date, *account.state.Closed)) {
			e.add("E-EVAL-BALANCE", diagnostic.Error, pending.span, pending.path)
			continue
		}
		actual := Zero()
		for _, event := range e.events {
			if accountWithin(pending.account, event.account) && event.currency == pending.currency && e.eventBeforeBalance(event, pending) {
				actual = actual.Add(event.amount)
			}
		}
		e.observeBalance(pending, actual)
		if !within(actual.Sub(pending.expected), pending.tolerance) {
			e.add("E-EVAL-BALANCE", diagnostic.Error, pending.span, pending.path)
		}
	}
	for name, account := range e.accounts {
		state := account.state
		state.Currencies = append([]string(nil), state.Currencies...)
		state.Balances = cloneDecimals(state.Balances)
		state.Positions = append([]Position(nil), state.Positions...)
		if state.Closed != nil {
			closed := *state.Closed
			state.Closed = &closed
		}
		e.result.Accounts[name] = state
	}
	e.result.Valid = true
	for _, d := range e.result.Diagnostics {
		if d.Severity == diagnostic.Error {
			e.result.Valid = false
			break
		}
	}
	e.result.Diagnostics = append([]diagnostic.Diagnostic(nil), e.result.Diagnostics...)
}

func accountWithin(parent, account string) bool {
	return account == parent || (len(account) > len(parent) && account[len(parent)] == ':' && strings.HasPrefix(account, parent))
}

// eventBeforeBalance reports whether an account event contributes to a
// balance assertion. Assertions include all earlier dates. Beancount sorts
// Balance directives ahead of ordinary same-day transactions, so same-day
// postings are deliberately excluded regardless of textual source position.
func (e *evaluator) eventBeforeBalance(event balanceEvent, balance pendingBalance) bool {
	eventDate, balanceDate := dateKey(event.date), dateKey(balance.date)
	if eventDate < balanceDate {
		return true
	}
	// Beancount's entry sort key places Balance directives before all ordinary
	// same-day transactions (regardless of their textual position). A posting
	// dated on the assertion day therefore cannot satisfy that assertion until
	// the following day.
	return false
}

func (e *evaluator) add(code string, severity diagnostic.Severity, span source.Span, path string) {
	d := diagnostic.New(code, severity, span).WithPath(path)
	e.result.Diagnostics = append(e.result.Diagnostics, d)
}

// addInventoryError emits E-EVAL-INVENTORY with message when one was recorded
// (a precise AVERAGE refusal reason), falling back to the catalog text.
func (e *evaluator) addInventoryError(span source.Span, message string) {
	d := diagnostic.New("E-EVAL-INVENTORY", diagnostic.Error, span, message).WithPath(e.pathFor(span))
	e.result.Diagnostics = append(e.result.Diagnostics, d)
}

func (e *evaluator) pathFor(span source.Span) string {
	if e.graph != nil {
		return e.graph.Path(span.File)
	}
	return ""
}

// normalizeCost collapses a cost spec's component values into one Cost:
// number-per-currency pairs merge additively (the beancount "{number #
// number}" form), and a date and label attach when present. ok is false when
// the components do not resolve to a single amount.
func normalizeCost(spec CostSpec) (Cost, bool) {
	cost := Cost{}
	for _, value := range spec.Components {
		switch value.Kind {
		case ValueAmount:
			if cost.Currency == "" {
				cost.Number = DecimalFromNumber(value.Amount.Number)
				cost.Currency = value.Amount.Currency
				cost.DecimalText = value.Amount.Number.DecimalText
				if cost.DecimalText == "" {
					cost.DecimalText = value.Amount.Number.Raw
				}
			}
		case ValueCurrency:
			if cost.Currency == "" {
				cost.Currency = value.String
			}
		case ValueDate:
			date := value.Date
			cost.Date = &date
		case ValueString:
			if !cost.LabelPresent {
				cost.Label = value.String
				cost.LabelPresent = true
			}
		}
	}
	if cost.Currency == "" {
		return Cost{}, false
	}
	return cost, true
}

func inferredToleranceForCurrency(postings []Posting, cur string) Decimal {
	maxScale := 0
	for _, posting := range postings {
		if posting.Units != nil && (cur == "" || posting.Units.Currency == cur) {
			raw := posting.Units.Number.Raw
			if dot := strings.IndexByte(raw, '.'); dot >= 0 {
				scale := len(raw) - dot - 1
				if scale > maxScale {
					maxScale = scale
				}
			}
		}
		if posting.Cost != nil {
			if cost, ok := normalizeCost(*posting.Cost); ok && (cur == "" || cost.Currency == cur) {
				raw := cost.Number.String()
				if dot := strings.IndexByte(raw, '.'); dot >= 0 {
					scale := len(raw) - dot - 1
					if scale > maxScale {
						maxScale = scale
					}
				}
			}
		}
		if posting.Price != nil && (cur == "" || posting.Price.Amount.Currency == cur) {
			raw := posting.Price.Amount.Number.Raw
			if dot := strings.IndexByte(raw, '.'); dot >= 0 {
				scale := len(raw) - dot - 1
				if scale > maxScale {
					maxScale = scale
				}
			}
		}
	}
	if maxScale == 0 {
		return Zero()
	}
	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(maxScale)), nil)
	return NewDecimal(new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Mul(denom, big.NewInt(2))))
}

func inferredTolerance(postings []Posting) Decimal {
	maxScale := 0
	for _, posting := range postings {
		if posting.Units == nil {
			continue
		}
		raw := posting.Units.Number.Raw
		if dot := strings.IndexByte(raw, '.'); dot >= 0 {
			scale := len(raw) - dot - 1
			if scale > maxScale {
				maxScale = scale
			}
		}
	}
	if maxScale == 0 {
		return Zero()
	}
	denom := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(maxScale)), nil)
	return NewDecimal(new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Mul(denom, big.NewInt(2))))
}

func decimalAdd(left, right Decimal) Decimal {
	return left.Add(right)
}

func within(value, tolerance Decimal) bool {
	if value.Sign() < 0 {
		value = value.Neg()
	}
	return value.Cmp(tolerance) <= 0
}

func cloneDecimals(values map[string]Decimal) map[string]Decimal {
	copyValues := make(map[string]Decimal, len(values))
	for key, value := range values {
		copyValues[key] = NewDecimal(value.Rat())
	}
	return copyValues
}

func contains(values []string, needle string) bool {
	for _, value := range values {
		if value == needle {
			return true
		}
	}
	return false
}

func dateAtLeast(left, right Date) bool { return dateKey(left) >= dateKey(right) }
func dateBefore(left, right Date) bool  { return dateKey(left) < dateKey(right) }

func dateKey(date Date) int {
	return date.Year*10000 + date.Month*100 + date.Day
}

// Account returns a deep copy of the account's evaluated state so callers
// cannot mutate the evaluation's internal balances.
func (e *Evaluation) Account(name string) (AccountState, bool) {
	if e == nil {
		return AccountState{}, false
	}
	state, ok := e.Accounts[name]
	if !ok {
		return AccountState{}, false
	}
	state.Balances = cloneDecimals(state.Balances)
	state.Currencies = append([]string(nil), state.Currencies...)
	state.Positions = append([]Position(nil), state.Positions...)
	return state, true
}

// String returns a concise summary of the evaluation's account count, price count, and validity.
func (e *Evaluation) String() string {
	if e == nil {
		return "<nil evaluation>"
	}
	return fmt.Sprintf("accounts=%d prices=%d valid=%t", len(e.Accounts), len(e.Prices), e.Valid)
}

func directiveLine(d Directive) Decimal {
	value := reflect.ValueOf(d)
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	if value.Kind() == reflect.Struct {
		field := value.FieldByName("Meta")
		if field.IsValid() && field.CanInterface() {
			if metadata, ok := field.Interface().([]Metadata); ok {
				for _, m := range metadata {
					if m.Key == "lineno" && m.Value.Kind == ValueNumber {
						return DecimalFromNumber(m.Value.Number)
					}
				}
			}
		}
	}
	return NewDecimal(new(big.Rat).SetInt64(int64(d.Span().StartLine)))
}

// quantizedDiffText renders a difference with at least the quantum implied by
// the assertion amount, matching the padded transaction narration upstream.
func quantizedDiffText(value Decimal, reference string) string {
	text := value.String()
	if strings.Contains(text, "/") {
		return text
	}
	quantum := 0
	if at := strings.IndexByte(reference, '.'); at >= 0 {
		quantum = len(reference) - at - 1
	}
	at := strings.IndexByte(text, '.')
	current := 0
	if at >= 0 {
		current = len(text) - at - 1
	}
	if current >= quantum {
		return text
	}
	if at < 0 {
		text += "."
	}
	for i := current; i < quantum; i++ {
		text += "0"
	}
	return text
}
