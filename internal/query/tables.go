// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.
package query

import (
	"math/big"
	"orangecount/internal/ledger"
	"path/filepath"
	"reflect"
	"sort"
)

// Table columns are bound before reading any rows. These standard schemas are
// separate from the legacy report adapter's presentation columns.
type sourceColumn struct {
	kind     string
	nullable bool
}

var standardTableSchemas = map[string]map[string]sourceColumn{
	"entries":      {"id": {"string", false}, "type": {"string", false}, "date": {"date", false}, "year": {"integer", false}, "month": {"integer", false}, "day": {"integer", false}, "filename": {"string", false}, "lineno": {"integer", false}, "flag": {"string", true}, "payee": {"string", true}, "narration": {"string", true}, "description": {"string", true}},
	"transactions": {"date": {"date", false}, "flag": {"string", false}, "payee": {"string", true}, "narration": {"string", false}},
	"accounts":     {"account": {"string", false}},
	"commodities":  {"date": {"date", false}, "name": {"string", false}},
	"balances":     {"date": {"date", false}, "account": {"string", false}, "amount": {"amount", false}, "tolerance": {"decimal", true}, "discrepancy": {"amount", true}},
	"notes":        {"date": {"date", false}, "account": {"string", false}, "comment": {"string", false}},
	"events":       {"date": {"date", false}, "type": {"string", false}, "description": {"string", false}},
	"documents":    {"date": {"date", false}, "account": {"string", false}, "filename": {"string", false}},
	"prices":       {"date": {"date", false}, "currency": {"string", false}, "amount": {"amount", false}},
}

func sourceAmount(value ledger.Amount) amountValue {
	return amountValue{Number: ledger.DecimalFromNumber(value.Number), Currency: value.Currency, Text: metadataDecimalValue(value.Number).Text}
}

var standardTableBuilders = map[string]func(ledger.Evaluation, *executionBudget) ([]Row, error){
	"transactions": transactionsRows,
	"accounts":     accountsRows,
	"commodities":  commoditiesRows,
	"balances":     balancesRows,
	"notes":        notesRows,
	"events":       eventsRows,
	"documents":    documentsRows,
	"prices":       pricesRows,
}

// Shared read-only collection values avoid allocating an empty map or slice
// for every posting row that has no metadata, tags or links.
var (
	emptyStringSet  = stringSet{}
	emptyListValue  = listValue{}
	emptyDictionary = dictionaryValue{}
)

func stringSetOrEmpty(values []string) stringSet {
	if len(values) == 0 {
		return emptyStringSet
	}
	return stringSet(values)
}

func metadataDictionaryOrEmpty(scope queryMetadata) (dictionaryValue, error) {
	if scope.Filename == "" && len(scope.Values) == 0 && !scope.HasTolerances {
		return emptyDictionary, nil
	}
	return metadataDictionary(scope)
}

func standardRows(table string, evaluation ledger.Evaluation, budget *executionBudget, includeID bool, needs postingColumnNeeds) ([]Row, error) {
	switch table {
	case "postings":
		return postingsStandardRows(evaluation, budget, includeID, needs)
	case "entries":
		return entriesRows(evaluation, budget, includeID)
	}
	builder, ok := standardTableBuilders[table]
	if !ok {
		return make([]Row, 0), nil
	}
	return builder(evaluation, budget)
}

// postingRowGroup keeps one transaction's rows contiguous so enrichment can
// share the directive id and transaction structure across all its postings.
type postingRowGroup struct {
	start, end  int
	entry       ledger.EntryRecord
	transaction ledger.Transaction
}

func postingsStandardRows(evaluation ledger.Evaluation, budget *executionBudget, includeID bool, needs postingColumnNeeds) ([]Row, error) {
	rows, groups, err := standardPostingRowsWithBudget(evaluation, budget, includeID, needs)
	if err != nil {
		return nil, err
	}
	root := sourceRoot(evaluation)
	for _, group := range groups {
		var id string
		if includeID {
			value, err := directiveID(group.entry, root)
			if err != nil {
				return nil, err
			}
			id = value
		}
		tx := group.transaction
		var tags, links, accounts stringSet
		if needs.tags {
			tags = stringSetOrEmpty(tx.Tags)
		}
		if needs.links {
			links = stringSetOrEmpty(tx.Links)
		}
		if needs.accounts {
			accounts = transactionAccounts(tx)
		}
		var entryRecord recordValue
		entryReady := false
		for _, row := range rows[group.start:group.end] {
			if err := enrichPostingRow(row, group.entry, tx, includeID, id, tags, links, accounts, &entryRecord, &entryReady, needs); err != nil {
				return nil, err
			}
		}
	}
	return rows, nil
}

func enrichPostingRow(row Row, record ledger.EntryRecord, tx ledger.Transaction, includeID bool, id string, tags, links, accounts stringSet, entryRecord *recordValue, entryReady *bool, needs postingColumnNeeds) error {
	if needs.rowType {
		row["type"] = "transaction"
	}
	if includeID {
		// postings.id is the parent transaction identifier, mirroring
		// upstream PostingsTable.id delegating to hash_entry(entry).
		row["id"] = id
	}
	if needs.meta {
		scope, _ := row["_posting_meta"].(queryMetadata)
		metadata, err := metadataDictionaryOrEmpty(scope)
		if err != nil {
			return err
		}
		row["meta"] = metadata
	}
	if needs.tags {
		row["tags"] = tags
	}
	if needs.links {
		row["links"] = links
	}
	if needs.accounts {
		row["accounts"] = accounts
	}
	if needs.otherAccounts {
		row["other_accounts"] = uniqueOtherAccounts(tx, row["_posting_index"])
	}
	if needs.entry {
		if !*entryReady {
			structure, err := transactionStructure(tx, record)
			if err != nil {
				return err
			}
			*entryRecord = structure
			*entryReady = true
		}
		row["entry"] = *entryRecord
	}
	if needs.costColumns {
		populatePostingCostColumns(row)
	}
	if needs.description {
		// The description is derived from the transaction, so it no longer
		// depends on the payee/narration row keys being stored.
		row["description"] = transactionDescription(tx.Payee, tx.Narration)
	}
	if needs.location {
		if filename, ok := row["filename"].(string); ok {
			row["location"] = filename + ":" + row["lineno"].(ledger.Decimal).String() + ":"
		}
	}
	return nil
}

// standardPostingRowsWithBudget mirrors postingRowsWithBudget for the typed
// standard postings table, pre-sizing the row slice and recording per-entry
// groups for shared enrichment.
func standardPostingRowsWithBudget(evaluation ledger.Evaluation, budget *executionBudget, includeID bool, needs postingColumnNeeds) ([]Row, []postingRowGroup, error) {
	capacity := 0
	groupCapacity := 0
	for _, entry := range evaluation.Entries {
		switch value := entry.Directive.(type) {
		case *ledger.Transaction:
			if value != nil {
				capacity += len(value.Postings)
				groupCapacity++
			}
		case ledger.Transaction:
			capacity += len(value.Postings)
			groupCapacity++
		}
	}
	rows := make([]Row, 0, capacity)
	groups := make([]postingRowGroup, 0, groupCapacity)
	// Only the query's referenced columns are stored, and the map is sized
	// for exactly those keys. The running balance inventory lives in
	// prepareBalanceStream, which runs only when the balance column is read.
	rowCapacity := postingRowKeyCapacity(needs, includeID, budget != nil)
	ordered := append([]ledger.EntryRecord(nil), evaluation.Entries...)
	var sortErr error
	sort.SliceStable(ordered, func(i, j int) bool {
		if sortErr != nil {
			return false
		}
		if sortErr = budget.step("source"); sortErr != nil {
			return false
		}
		if ordered[i].Date.Year != ordered[j].Date.Year {
			return ordered[i].Date.Year < ordered[j].Date.Year
		}
		if ordered[i].Date.Month != ordered[j].Date.Month {
			return ordered[i].Date.Month < ordered[j].Date.Month
		}
		return ordered[i].Date.Day < ordered[j].Date.Day
	})
	if sortErr != nil {
		return nil, nil, sortErr
	}
	for _, entry := range ordered {
		if err := budget.step("source"); err != nil {
			return nil, nil, err
		}
		var transaction *ledger.Transaction
		switch value := entry.Directive.(type) {
		case *ledger.Transaction:
			transaction = value
		case ledger.Transaction:
			copy := value
			transaction = &copy
		}
		if transaction == nil {
			continue
		}
		groupStart := len(rows)
		var year, month, day ledger.Decimal
		if needs.dateParts {
			year = datePartDecimal(transaction.Date, "year")
			month = datePartDecimal(transaction.Date, "month")
			day = datePartDecimal(transaction.Date, "day")
		}
		for postingIndex, posting := range transaction.Postings {
			if err := budget.step("source"); err != nil {
				return nil, nil, err
			}
			if budget != nil && posting.Units != nil {
				if err := budget.numericValue(ledger.NewDecimal(posting.Units.Number.Rat)); err != nil {
					return nil, nil, err
				}
				if err := budget.decimalText(posting.Units.Number.Raw); err != nil {
					return nil, nil, err
				}
				if posting.Price != nil {
					if err := budget.decimalText(posting.Price.Amount.Number.Raw); err != nil {
						return nil, nil, err
					}
				}
				if posting.Cost != nil {
					for _, component := range posting.Cost.Components {
						if component.Kind == ledger.ValueAmount {
							if err := budget.decimalText(component.Amount.Number.Raw); err != nil {
								return nil, nil, err
							}
						}
					}
				}
			}
			row := make(Row, rowCapacity)
			if budget != nil {
				row["_query_execution"] = budget
			}
			if needs.date {
				row["date"] = transaction.Date.Raw
			}
			if needs.account {
				row["account"] = posting.Account
			}
			if needs.flag {
				row["flag"] = transaction.Flag
			}
			if needs.postingFlag {
				if posting.Flag == "" {
					row["posting_flag"] = nil
				} else {
					row["posting_flag"] = posting.Flag
				}
			}
			if needs.narration {
				row["narration"] = transaction.Narration
			}
			if needs.payee {
				if transaction.HasPayee || transaction.Payee != "" {
					row["payee"] = transaction.Payee
				} else {
					row["payee"] = nil
				}
			}
			if needs.dateParts {
				row["year"] = year
				row["month"] = month
				row["day"] = day
			}
			if posting.Units != nil {
				if needs.currency {
					row["currency"] = posting.Units.Currency
				}
				if needs.number {
					// number() reads the decimal value from "number" and the
					// exact spelling from "_number_source".
					row["number"] = ledger.DecimalFromNumber(posting.Units.Number)
					row["_number_source"] = posting.Units.Number
				}
				if needs.price && posting.Price != nil {
					row["price"] = queryUnitPrice(posting)
				}
				if needs.position {
					position := queryPosition(posting)
					row["position"] = position
					if needs.weight {
						if position.Cost != nil || posting.Price == nil {
							row["weight"] = positionCost(position)
						} else {
							row["weight"] = queryPriceWeight(posting)
						}
					}
				}
				if needs.otherAccounts {
					row["_posting_index"] = postingIndex
				}
				if needs.transaction {
					row["_transaction"] = *transaction
				}
			}
			// The source location is only produced for queries that read the
			// location columns or the posting metadata that embeds them.
			line := 0
			postingFile := ""
			if needs.location || needs.id || needs.meta {
				row["filename"] = entry.File
				row["lineno"] = ledger.NewDecimal(new(big.Rat).SetInt64(int64(posting.At.StartLine)))
				line = posting.At.StartLine
				if posting.SourceMetadata.Present {
					row["filename"] = posting.SourceMetadata.File
					line = posting.SourceMetadata.Line
					row["lineno"] = ledger.NewDecimal(new(big.Rat).SetInt64(int64(line)))
				}
				if line <= 0 || row["filename"] == "" {
					row["filename"], row["lineno"] = nil, nil
				}
				postingFile, _ = row["filename"].(string)
			}
			if needs.meta {
				row["_posting_meta"] = queryMetadata{Values: posting.Meta, Filename: postingFile, Line: line}
				row["_entry_meta"] = queryMetadata{Values: transaction.Meta, Filename: entry.File, Line: entry.Span.StartLine, HasTolerances: !posting.SourceMetadata.Present, Tolerances: transaction.Tolerances}
			}
			rows = append(rows, row)
		}
		if len(rows) > groupStart {
			groups = append(groups, postingRowGroup{start: groupStart, end: len(rows), entry: entry, transaction: *transaction})
		}
	}
	return rows, groups, nil
}

// postingRowKeyCapacity counts the keys standardPostingRowsWithBudget and
// enrichPostingRow store for one posting row, so the map is allocated once at
// exactly the size the query's referenced columns need.
func postingRowKeyCapacity(needs postingColumnNeeds, includeID, withBudget bool) int {
	capacity := 0
	add := func(needed bool, keys int) {
		if needed {
			capacity += keys
		}
	}
	add(withBudget, 1)                               // _query_execution
	add(needs.date, 1)                               // date
	add(needs.account, 1)                            // account
	add(needs.flag, 1)                               // flag
	add(needs.postingFlag, 1)                        // posting_flag
	add(needs.narration, 1)                          // narration
	add(needs.payee, 1)                              // payee
	add(needs.dateParts, 3)                          // year, month, day
	add(needs.currency, 1)                           // currency
	add(needs.number, 2)                             // number, _number_source
	add(needs.price, 1)                              // price
	add(needs.position, 1)                           // position
	add(needs.weight, 1)                             // weight
	add(needs.otherAccounts, 2)                      // _posting_index, other_accounts
	add(needs.transaction, 1)                        // _transaction
	add(needs.location || needs.id || needs.meta, 2) // filename, lineno
	add(needs.meta, 3)                               // _posting_meta, _entry_meta, meta
	add(needs.rowType, 1)                            // type
	add(includeID, 1)                                // id
	add(needs.tags, 1)                               // tags
	add(needs.links, 1)                              // links
	add(needs.accounts, 1)                           // accounts
	add(needs.entry, 1)                              // entry
	add(needs.costColumns, 4)                        // cost_label, cost_number, cost_currency, cost_date
	add(needs.description, 1)                        // description
	add(needs.location, 1)                           // location
	return capacity
}

func uniqueOtherAccounts(tx ledger.Transaction, postingIndex any) listValue {
	if len(tx.Postings) <= 1 {
		return emptyListValue
	}
	others := make(stringSet, 0, len(tx.Postings)-1)
	for index, posting := range tx.Postings {
		if index != postingIndex {
			others = append(others, posting.Account)
		}
	}
	if len(others) == 0 {
		return emptyListValue
	}
	sort.Strings(others)
	unique := make(listValue, 0, len(others))
	previous := ""
	for i, account := range others {
		if i == 0 || account != previous {
			unique = append(unique, account)
		}
		previous = account
	}
	return unique
}

func populatePostingCostColumns(row Row) {
	position, _ := row["position"].(positionValue)
	row["cost_label"] = ""
	cost := position.Cost
	if cost == nil {
		return
	}
	row["cost_number"] = cost.Number
	row["cost_currency"] = cost.Currency
	row["cost_label"] = nil
	if cost.Date != nil {
		row["cost_date"] = *cost.Date
	}
	if cost.Label != nil {
		row["cost_label"] = *cost.Label
	}
}

func derefDirective(directive ledger.Directive) (ledger.Directive, bool) {
	// Parsed and generated core directives may be pointers or values.
	v := reflect.ValueOf(directive)
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, false
		}
		directive = v.Elem().Interface().(ledger.Directive)
	}
	return directive, true
}

func newStandardRow(entry ledger.EntryRecord, directive ledger.Directive, budget *executionBudget) (Row, error) {
	date := entry.Date
	row := Row{"date": date.Raw, "_query_execution": budget}
	scope := directiveMetadata(directive, entry)
	metadata, err := metadataDictionaryOrEmpty(scope)
	if err != nil {
		return nil, err
	}
	row["meta"] = metadata
	row["_posting_meta"] = scope
	return row, nil
}

func collectStandardRows(evaluation ledger.Evaluation, budget *executionBudget, visit func(ledger.EntryRecord, ledger.Directive) (Row, bool, error)) ([]Row, error) {
	rows := make([]Row, 0, len(evaluation.Entries))
	for _, entry := range evaluation.Entries {
		if err := budget.step("source"); err != nil {
			return nil, err
		}
		if !entry.Date.Valid() {
			continue
		}
		directive, ok := derefDirective(entry.Directive)
		if !ok {
			continue
		}
		row, keep, err := visit(entry, directive)
		if err != nil {
			return nil, err
		}
		if keep {
			rows = append(rows, row)
		}
	}
	return rows, nil
}

func entriesRows(evaluation ledger.Evaluation, budget *executionBudget, includeID bool) ([]Row, error) {
	root := sourceRoot(evaluation)
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		row, err := newStandardRow(entry, directive, budget)
		if err != nil {
			return nil, false, err
		}
		if includeID {
			// The id column is the directive's stable identity, computed the
			// way beancount.core.compare.hash_entry does.
			id, err := directiveID(entry, root)
			if err != nil {
				return nil, false, err
			}
			row["id"] = id
		}
		date := entry.Date
		row["type"] = string(directive.Kind())
		row["year"] = datePartDecimal(date, "year")
		row["month"] = datePartDecimal(date, "month")
		row["day"] = datePartDecimal(date, "day")
		row["filename"] = entry.File
		row["lineno"] = ledger.NewDecimal(new(big.Rat).SetInt64(int64(entry.Span.StartLine)))
		row["accounts"] = directiveAccounts(directive)
		if tx, ok := directive.(ledger.Transaction); ok {
			transactionColumns(row, tx)
		}
		if note, ok := directive.(ledger.Note); ok {
			row["tags"] = stringSetOrEmpty(note.Tags)
			row["links"] = stringSetOrEmpty(note.Links)
		}
		if doc, ok := directive.(ledger.Document); ok {
			row["tags"] = stringSetOrEmpty(doc.Tags)
			row["links"] = stringSetOrEmpty(doc.Links)
		}
		return row, true, nil
	})
}

func transactionsRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		tx, ok := directive.(ledger.Transaction)
		if !ok {
			return nil, false, nil
		}
		row, err := newStandardRow(entry, directive, budget)
		if err != nil {
			return nil, false, err
		}
		transactionColumns(row, tx)
		return row, true, nil
	})
}

func accountsRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	accountsLifecycle, err := accountStructures(evaluation, budget)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		var account string
		switch d := directive.(type) {
		case ledger.Open:
			account = d.Account
		case ledger.Close:
			account = d.Account
		default:
			return nil, false, nil
		}
		if seen[account] {
			return nil, false, nil
		}
		seen[account] = true
		row, err := newStandardRow(entry, directive, budget)
		if err != nil {
			return nil, false, err
		}
		row["account"] = account
		row["open"], row["close"] = accountsLifecycle[account][0], accountsLifecycle[account][1]
		return row, true, nil
	})
}

func commoditiesRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		switch commodity := directive.(type) {
		case ledger.Commodity:
			row, err := newStandardRow(entry, directive, budget)
			if err != nil {
				return nil, false, err
			}
			row["name"] = commodity.Currency
			return row, true, nil
		default:
			return nil, false, nil
		}
	})
}

func balancesRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		switch bal := directive.(type) {
		case ledger.Balance:
			row, err := newStandardRow(entry, directive, budget)
			if err != nil {
				return nil, false, err
			}
			row["account"] = bal.Account
			row["amount"] = sourceAmount(bal.Amount)
			if bal.Tolerance != nil {
				row["tolerance"] = ledger.DecimalFromNumber(*bal.Tolerance)
			}
			// BeanQuery reports the assertion difference it observed; a holding
			// assertion keeps the column NULL.
			if bal.DiffAmount != nil {
				row["discrepancy"] = sourceAmount(*bal.DiffAmount)
			}
			return row, true, nil
		default:
			return nil, false, nil
		}
	})
}

func notesRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		switch note := directive.(type) {
		case ledger.Note:
			row, err := newStandardRow(entry, directive, budget)
			if err != nil {
				return nil, false, err
			}
			row["account"] = note.Account
			row["comment"] = note.Comment
			row["tags"] = stringSetOrEmpty(note.Tags)
			row["links"] = stringSetOrEmpty(note.Links)
			return row, true, nil
		default:
			return nil, false, nil
		}
	})
}

func eventsRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		switch event := directive.(type) {
		case ledger.Event:
			row, err := newStandardRow(entry, directive, budget)
			if err != nil {
				return nil, false, err
			}
			row["type"] = event.Type
			row["description"] = event.Value
			return row, true, nil
		default:
			return nil, false, nil
		}
	})
}

func documentsRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		switch doc := directive.(type) {
		case ledger.Document:
			row, err := newStandardRow(entry, directive, budget)
			if err != nil {
				return nil, false, err
			}
			row["account"] = doc.Account
			row["tags"] = stringSetOrEmpty(doc.Tags)
			row["links"] = stringSetOrEmpty(doc.Links)
			if len(doc.Filenames) > 0 {
				name := doc.Filenames[0]
				if !filepath.IsAbs(name) {
					name = filepath.Join(filepath.Dir(entry.File), name)
				}
				row["filename"] = filepath.Clean(name)
			}
			return row, true, nil
		default:
			return nil, false, nil
		}
	})
}

func pricesRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		switch price := directive.(type) {
		case ledger.Price:
			row, err := newStandardRow(entry, directive, budget)
			if err != nil {
				return nil, false, err
			}
			row["currency"] = price.Currency
			row["amount"] = sourceAmount(price.Amount)
			return row, true, nil
		default:
			return nil, false, nil
		}
	})
}
func transactionColumns(row Row, tx ledger.Transaction) {
	row["tags"] = stringSetOrEmpty(tx.Tags)
	row["links"] = stringSetOrEmpty(tx.Links)
	row["accounts"] = transactionAccounts(tx)
	row["flag"] = tx.Flag
	row["narration"] = tx.Narration
	if tx.Payee != "" || tx.HasPayee {
		row["payee"] = tx.Payee
	}
	row["description"] = transactionDescription(tx.Payee, tx.Narration)
}
func transactionDescription(payee, narration any) string {
	payeeText, _ := payee.(string)
	narrationText, _ := narration.(string)
	switch {
	case payeeText == "":
		return narrationText
	case narrationText == "":
		return payeeText
	default:
		return payeeText + " | " + narrationText
	}
}

func directiveMetadata(d ledger.Directive, entry ledger.EntryRecord) queryMetadata {
	v := reflect.ValueOf(d)
	if v.Kind() == reflect.Pointer {
		v = v.Elem()
	}
	var values []ledger.Metadata
	if field := v.FieldByName("Meta"); field.IsValid() {
		values, _ = field.Interface().([]ledger.Metadata)
	}
	scope := queryMetadata{Values: values, Filename: entry.File, Line: entry.Span.StartLine}
	if tx, ok := d.(ledger.Transaction); ok {
		scope.HasTolerances = tx.Tolerances != nil
		scope.Tolerances = tx.Tolerances
	}
	return scope
}
func transactionAccounts(tx ledger.Transaction) stringSet {
	if len(tx.Postings) == 0 {
		return emptyStringSet
	}
	accounts := make(stringSet, 0, len(tx.Postings))
	for _, p := range tx.Postings {
		accounts = append(accounts, p.Account)
	}
	return accounts
}
func directiveAccounts(d ledger.Directive) stringSet {
	if tx, ok := d.(ledger.Transaction); ok {
		return transactionAccounts(tx)
	}
	if pad, ok := d.(ledger.Pad); ok {
		return stringSet{pad.Account, pad.SourceAccount}
	}
	v := reflect.ValueOf(d)
	accounts := stringSet{}
	if field := v.FieldByName("Account"); field.IsValid() {
		accounts = append(accounts, field.String())
	}
	if custom, ok := d.(ledger.Custom); ok {
		for _, value := range custom.Values {
			if value.Kind == ledger.ValueAccount {
				accounts = append(accounts, value.String)
			}
		}
	}
	if len(accounts) == 0 {
		return emptyStringSet
	}
	return accounts
}
func transactionStructure(tx ledger.Transaction, entry ledger.EntryRecord) (recordValue, error) {
	metadata, err := metadataDictionaryOrEmpty(directiveMetadata(tx, entry))
	if err != nil {
		return recordValue{}, err
	}
	fields := dictionaryValue{"meta": metadata, "date": tx.Date, "flag": tx.Flag, "payee": nil, "narration": tx.Narration, "tags": stringSetOrEmpty(tx.Tags), "links": stringSetOrEmpty(tx.Links), "accounts": transactionAccounts(tx)}
	if tx.HasPayee || tx.Payee != "" {
		fields["payee"] = tx.Payee
	}
	return recordValue{kind: "transaction", fields: fields}, nil
}
func accountStructures(e ledger.Evaluation, budget *executionBudget) (map[string][2]any, error) {
	result := map[string][2]any{}
	for _, entry := range e.Entries {
		if err := budget.step("source"); err != nil {
			return nil, err
		}
		d := entry.Directive
		v := reflect.ValueOf(d)
		if v.Kind() == reflect.Pointer {
			d = v.Elem().Interface().(ledger.Directive)
		}
		switch value := d.(type) {
		case ledger.Open:
			metadata, err := metadataDictionaryOrEmpty(directiveMetadata(d, entry))
			if err != nil {
				return nil, err
			}
			fields := dictionaryValue{"meta": metadata, "date": value.Date, "account": value.Account, "currencies": nil, "booking": nil}
			if value.Currencies != nil {
				list := listValue{}
				for _, c := range value.Currencies {
					list = append(list, c)
				}
				fields["currencies"] = list
			}
			if value.Booking != "" {
				fields["booking"] = value.Booking
			}
			pair := result[value.Account]
			pair[0] = recordValue{kind: "open", fields: fields}
			result[value.Account] = pair
		case ledger.Close:
			metadata, err := metadataDictionaryOrEmpty(directiveMetadata(d, entry))
			if err != nil {
				return nil, err
			}
			pair := result[value.Account]
			pair[1] = recordValue{kind: "close", fields: dictionaryValue{"meta": metadata, "date": value.Date, "account": value.Account}}
			result[value.Account] = pair
		}
	}
	return result, nil
}
func init() {
	for table, columns := range standardTableSchemas {
		if table != "accounts" {
			columns["meta"] = sourceColumn{"dictionary", false}
		}
		switch table {
		case "transactions", "notes", "documents":
			columns["tags"] = sourceColumn{"set<string>", false}
			columns["links"] = sourceColumn{"set<string>", false}
		case "entries":
			columns["tags"] = sourceColumn{"set<string>", true}
			columns["links"] = sourceColumn{"set<string>", true}
		case "accounts":
			columns["open"] = sourceColumn{"open", true}
			columns["close"] = sourceColumn{"close", true}
		}
		if table == "transactions" || table == "entries" {
			columns["accounts"] = sourceColumn{"set<string>", false}
		}
	}
}

// Wildcards use upstream's declared order, independent of whether rows exist.
// meta is omitted by ordinary directive tables, included by EntriesTable.
func expandStandardWildcard(q *Query, table string) {
	schemas := map[string][]string{
		"postings":     {"date", "flag", "payee", "narration", "position"},
		"entries":      {"id", "type", "filename", "lineno", "date", "year", "month", "day", "flag", "payee", "narration", "description", "tags", "links", "meta", "accounts"},
		"transactions": {"date", "flag", "payee", "narration", "tags", "links", "accounts"},
		"accounts":     {"account", "open", "close"},
		"commodities":  {"meta", "date", "name"},
		"balances":     {"date", "account", "amount", "tolerance", "discrepancy"},
		"notes":        {"date", "account", "comment", "tags", "links"},
		"events":       {"date", "type", "description"},
		"documents":    {"date", "account", "filename", "tags", "links"},
		"prices":       {"date", "currency", "amount"},
	}
	selectItems := []SelectItem{}
	for _, item := range q.Select {
		if _, ok := item.Expr.(starExpr); !ok {
			selectItems = append(selectItems, item)
			continue
		}
		for _, column := range schemas[table] {
			selectItems = append(selectItems, SelectItem{Expr: fieldExpr{name: column}, sourceTitle: column})
		}
	}
	q.Select = selectItems
}

// sourceRoot is the directory directive ids normalize source filenames
// against. Keeping it on the evaluation makes the id independent of the
// checkout location while still derived from the ledger's own layout.
func sourceRoot(evaluation ledger.Evaluation) string {
	if evaluation.EntryPath == "" {
		return ""
	}
	return filepath.Dir(evaluation.EntryPath)
}
