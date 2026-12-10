// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.
package query

import (
	"math/big"
	"orangecount/internal/ledger"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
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
	"postings":     postingsStandardRows,
	"entries":      entriesRows,
	"transactions": transactionsRows,
	"accounts":     accountsRows,
	"commodities":  commoditiesRows,
	"balances":     balancesRows,
	"notes":        notesRows,
	"events":       eventsRows,
	"documents":    documentsRows,
	"prices":       pricesRows,
}

func standardRows(table string, evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	builder, ok := standardTableBuilders[table]
	if !ok {
		return make([]Row, 0), nil
	}
	return builder(evaluation, budget)
}

func postingsStandardRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	rows, err := postingRowsWithBudget(evaluation, true, budget)
	for _, row := range rows {
		if enrichErr := enrichPostingRow(row, evaluation); enrichErr != nil {
			return nil, enrichErr
		}
	}
	return rows, err
}

func enrichPostingRow(row Row, evaluation ledger.Evaluation) error {
	row["type"] = "transaction"
	tx, _ := row["_transaction"].(ledger.Transaction)
	record, _ := row["_entry_record"].(ledger.EntryRecord)
	// postings.id is the parent transaction identifier, mirroring
	// upstream PostingsTable.id delegating to hash_entry(entry).
	id, err := directiveID(record, sourceRoot(evaluation))
	if err != nil {
		return err
	}
	row["id"] = id
	scope, _ := row["_posting_meta"].(queryMetadata)
	metadata, err := metadataDictionary(scope)
	if err != nil {
		return err
	}
	row["meta"] = metadata
	row["tags"] = stringSet(tx.Tags)
	row["links"] = stringSet(tx.Links)
	row["accounts"] = transactionAccounts(tx)
	row["other_accounts"] = uniqueOtherAccounts(tx, row["_posting_index"])
	row["entry"], err = transactionStructure(tx, record)
	if err != nil {
		return err
	}
	populatePostingCostColumns(row)
	row["description"] = transactionDescription(row["payee"], row["narration"])
	if row["payee"] == "" && row["_payee_present"] != true {
		row["payee"] = nil
	}
	if row["posting_flag"] == "" {
		row["posting_flag"] = nil
	}
	if row["filename"] != nil {
		row["location"] = row["filename"].(string) + ":" + row["lineno"].(ledger.Decimal).String() + ":"
	}
	return nil
}

func uniqueOtherAccounts(tx ledger.Transaction, postingIndex any) listValue {
	others := stringSet{}
	for index, posting := range tx.Postings {
		if index != postingIndex {
			others = append(others, posting.Account)
		}
	}
	sort.Strings(others)
	unique := listValue{}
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
	metadata, err := metadataDictionary(scope)
	if err != nil {
		return nil, err
	}
	row["meta"] = metadata
	row["_posting_meta"] = scope
	return row, nil
}

func collectStandardRows(evaluation ledger.Evaluation, budget *executionBudget, visit func(ledger.EntryRecord, ledger.Directive) (Row, bool, error)) ([]Row, error) {
	rows := make([]Row, 0)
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

func entriesRows(evaluation ledger.Evaluation, budget *executionBudget) ([]Row, error) {
	root := sourceRoot(evaluation)
	return collectStandardRows(evaluation, budget, func(entry ledger.EntryRecord, directive ledger.Directive) (Row, bool, error) {
		row, err := newStandardRow(entry, directive, budget)
		if err != nil {
			return nil, false, err
		}
		// The id column is the directive's stable identity, computed the
		// way beancount.core.compare.hash_entry does.
		id, err := directiveID(entry, root)
		if err != nil {
			return nil, false, err
		}
		date := entry.Date
		row["id"] = id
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
			row["tags"] = stringSet(note.Tags)
			row["links"] = stringSet(note.Links)
		}
		if doc, ok := directive.(ledger.Document); ok {
			row["tags"] = stringSet(doc.Tags)
			row["links"] = stringSet(doc.Links)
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
			row["tags"] = stringSet(note.Tags)
			row["links"] = stringSet(note.Links)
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
			row["tags"] = stringSet(doc.Tags)
			row["links"] = stringSet(doc.Links)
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
	row["tags"] = stringSet(tx.Tags)
	row["links"] = stringSet(tx.Links)
	row["accounts"] = transactionAccounts(tx)
	row["flag"] = tx.Flag
	row["narration"] = tx.Narration
	if tx.Payee != "" || tx.HasPayee {
		row["payee"] = tx.Payee
	}
	row["description"] = transactionDescription(tx.Payee, tx.Narration)
}
func transactionDescription(payee, narration any) string {
	parts := []string{}
	for _, v := range []any{payee, narration} {
		if text, ok := v.(string); ok && text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, " | ")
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
	accounts := stringSet{}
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
	return accounts
}
func transactionStructure(tx ledger.Transaction, entry ledger.EntryRecord) (recordValue, error) {
	metadata, err := metadataDictionary(directiveMetadata(tx, entry))
	if err != nil {
		return recordValue{}, err
	}
	fields := dictionaryValue{"meta": metadata, "date": tx.Date, "flag": tx.Flag, "payee": nil, "narration": tx.Narration, "tags": stringSet(tx.Tags), "links": stringSet(tx.Links), "accounts": transactionAccounts(tx)}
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
			metadata, err := metadataDictionary(directiveMetadata(d, entry))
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
			metadata, err := metadataDictionary(directiveMetadata(d, entry))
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
		"postings":     {"id", "date", "flag", "payee", "narration", "position"},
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
