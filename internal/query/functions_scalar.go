// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0.

package query

import (
	"fmt"
	"math/big"
	"strings"
	"time"

	"orangecount/internal/ledger"
)

func bigRatInt(value int) *big.Rat { return big.NewRat(int64(value), 1) }

// todayDate returns the wall-clock date the way today() documents it.
func todayDate() string { return time.Now().UTC().Format(isoDateLayout) }

// scalarBinder compiles one BeanQuery scalar function call into a typedExpr.
type scalarBinder func(call *scalarCall) (typedExpr, error)

// scalarBinders maps BeanQuery scalar function names to their typed binders.
// Aggregate and cast functions keep their dedicated branches in typed.go.
var scalarBinders = map[string]scalarBinder{
	// Date and time functions.
	"today":      bindToday,
	"yearmonth":  bindYearMonth,
	"quarter":    bindDateString(quarterOf),
	"weekday":    bindDateString(weekdayOf),
	"date_add":   bindDateAdd,
	"date_diff":  bindDateDiff,
	"date_part":  bindDatePart,
	"date_trunc": bindDateTrunc,
	"date_bin":   bindDateBin,
	"parse_date": bindParseDate,

	// String and regex functions.
	"upper":     bindCaseTransform(strings.ToUpper),
	"lower":     bindCaseTransform(strings.ToLower),
	"substr":    bindSubstr,
	"splitcomp": bindSplitComp,
	"maxwidth":  bindMaxWidth,
	"grep":      bindGrep,
	"grepn":     bindGrepN,
	"subst":     bindSubst,
	"repr":      bindRepr,

	// Account functions.
	"root":            bindRoot,
	"parent":          bindAccountTransform(accountParent),
	"leaf":            bindAccountTransform(accountLeaf),
	"account_sortkey": bindAccountSortKey,
	"has_account":     bindHasAccount,

	// Collection and metadata functions.
	"length":         bindLength,
	"joinstr":        bindJoinStr,
	"findfirst":      bindFindFirst,
	"empty":          bindEmpty,
	"getitem":        bindGetItem,
	"open_date":      bindAccountLifecycleDate(false),
	"close_date":     bindAccountLifecycleDate(true),
	"open_meta":      bindOpenMeta,
	"commodity_meta": bindCommodityMeta,
	"currency_meta":  bindCommodityMeta,

	// Numeric and math functions.
	"round":   bindRound,
	"safediv": bindSafeDiv,
	"neg":     bindNeg,
	"possign": bindPosSign,

	// Position, inventory, amount, and price functions.
	"getprice":        bindGetPrice,
	"convert":         bindConvert,
	"value":           bindMarketValue,
	"only":            bindOnly,
	"filter_currency": bindFilterCurrency,
	"commodity":       bindCommodity,
}

func (compiler typedCompiler) compileScalar(node functionExpr) (typedExpr, bool, error) {
	binder, ok := scalarBinders[node.name]
	if !ok {
		return typedExpr{}, false, nil
	}
	compiled, err := compiler.compileScalarCall(node, binder)
	return compiled, true, err
}

func (compiler typedCompiler) compileScalarCall(node functionExpr, binder scalarBinder) (typedExpr, error) {
	args := make([]typedExpr, 0, len(node.args))
	for _, expr := range node.args {
		arg, err := compiler.compile(expr)
		if err != nil {
			return typedExpr{}, err
		}
		args = append(args, arg)
	}
	call := &scalarCall{
		compiler: compiler,
		name:     node.name,
		exprText: node.String(),
		args:     args,
	}
	return binder(call)
}

// scalarCall carries the compiled arguments and shared helpers for a single
// scalar function binding.
type scalarCall struct {
	compiler typedCompiler
	name     string
	exprText string
	args     []typedExpr
}

func (sc *scalarCall) fail(format string, args ...any) (typedExpr, error) {
	return typedExpr{}, typedFailure("type-mismatch", format, args...)
}

func (sc *scalarCall) expect(kinds ...string) error {
	if len(sc.args) != len(kinds) {
		return fmt.Errorf("no typed signature for %s with %d arguments", sc.name, len(sc.args))
	}
	for i, kind := range kinds {
		if kind != "" && sc.args[i].kind != kind {
			return fmt.Errorf("no typed signature for %s(%s)", sc.name, sc.args[i].kind)
		}
	}
	return nil
}

func (sc *scalarCall) result(kind string, value func(Row, []Row) (any, error)) typedExpr {
	return typedExpr{
		name:     sc.exprText,
		kind:     kind,
		nullable: true,
		value:    value,
	}
}

func (sc *scalarCall) stringArg(row Row, rows []Row, index int) (string, error) {
	value, err := sc.args[index].eval(row, rows)
	if err != nil || value == nil {
		return "", err
	}
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("argument %d must be a string", index+1)
	}
	return text, nil
}

func (sc *scalarCall) intArg(row Row, rows []Row, index int) (int, error) {
	value, err := sc.args[index].eval(row, rows)
	if err != nil || value == nil {
		return 0, err
	}
	number, ok := decimalValue(value)
	if !ok || !number.Rat().IsInt() {
		return 0, fmt.Errorf("argument %d must be an integer", index+1)
	}
	return int(number.Rat().Num().Int64()), nil
}

func (sc *scalarCall) dateArg(row Row, rows []Row, index int) (*ledger.Date, error) {
	value, err := sc.args[index].eval(row, rows)
	if err != nil || value == nil {
		return nil, err
	}
	text, ok := value.(string)
	if !ok {
		return nil, fmt.Errorf("argument %d must be a date", index+1)
	}
	parsed, err := time.Parse(isoDateLayout, text)
	if err != nil {
		return nil, fmt.Errorf("argument %d must be a date", index+1)
	}
	return &ledger.Date{
		Raw:   parsed.Format(isoDateLayout),
		Year:  parsed.Year(),
		Month: int(parsed.Month()),
		Day:   parsed.Day(),
	}, nil
}

// --- Date and time binders ---

func bindToday(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect(); err != nil {
		return sc.fail("%v", err)
	}
	result := sc.result("date", func(Row, []Row) (any, error) { return todayDate(), nil })
	result.nullable = false
	return result, nil
}

func bindYearMonth(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("date"); err != nil {
		return sc.fail("%v", err)
	}
	result := sc.result("date", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil || text == "" {
			return nil, err
		}
		return yearMonth(text)
	})
	result.nullable = sc.args[0].nullable
	return result, nil
}

func bindDateString(fn func(string) (string, error)) scalarBinder {
	return func(sc *scalarCall) (typedExpr, error) {
		if err := sc.expect("date"); err != nil {
			return sc.fail("%v", err)
		}
		result := sc.result("string", func(row Row, rows []Row) (any, error) {
			text, err := sc.stringArg(row, rows, 0)
			if err != nil || text == "" {
				return nil, err
			}
			return fn(text)
		})
		result.nullable = sc.args[0].nullable
		return result, nil
	}
}

func bindDateAdd(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("date", "integer"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("date", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil || text == "" {
			return nil, err
		}
		days, err := sc.intArg(row, rows, 1)
		if err != nil {
			return nil, err
		}
		return dateAdd(text, days)
	}), nil
}

func bindDateDiff(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("date", "date"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("integer", func(row Row, rows []Row) (any, error) {
		left, err := sc.stringArg(row, rows, 0)
		if err != nil || left == "" {
			return nil, err
		}
		right, err := sc.stringArg(row, rows, 1)
		if err != nil || right == "" {
			return nil, err
		}
		return dateDifference(left, right)
	}), nil
}

func bindDatePart(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string", "date"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("integer", func(row Row, rows []Row) (any, error) {
		part, err := sc.stringArg(row, rows, 0)
		if err != nil || part == "" {
			return nil, err
		}
		text, err := sc.stringArg(row, rows, 1)
		if err != nil || text == "" {
			return nil, err
		}
		return datePart(part, text)
	}), nil
}

func bindDateTrunc(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string", "date"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("date", func(row Row, rows []Row) (any, error) {
		part, err := sc.stringArg(row, rows, 0)
		if err != nil || part == "" {
			return nil, err
		}
		text, err := sc.stringArg(row, rows, 1)
		if err != nil || text == "" {
			return nil, err
		}
		return dateTrunc(part, text)
	}), nil
}

func bindDateBin(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("interval", "date", "date"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("date", func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		text, err := sc.stringArg(row, rows, 1)
		if err != nil || text == "" {
			return nil, err
		}
		origin, err := sc.stringArg(row, rows, 2)
		if err != nil || origin == "" {
			return nil, err
		}
		return dateBin(value.(Interval), text, origin)
	}), nil
}

func bindParseDate(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 1 || len(sc.args) > 2 || sc.args[0].kind != "string" {
		return sc.fail("no typed signature for parse_date")
	}
	return sc.result("date", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil || text == "" {
			return nil, err
		}
		layout := isoDateLayout
		if len(sc.args) == 2 {
			prompt, err := sc.stringArg(row, rows, 1)
			if err != nil || prompt == "" {
				return nil, err
			}
			layout = strftimeLayout(prompt)
		}
		parsed, err := time.Parse(layout, text)
		if err != nil {
			return nil, nil
		}
		return parsed.Format(isoDateLayout), nil
	}), nil
}

// --- String and regex binders ---

func bindCaseTransform(transform func(string) string) scalarBinder {
	return func(sc *scalarCall) (typedExpr, error) {
		if err := sc.expect("string"); err != nil {
			return sc.fail("%v", err)
		}
		result := sc.result("string", func(row Row, rows []Row) (any, error) {
			text, err := sc.stringArg(row, rows, 0)
			if err != nil {
				return nil, err
			}
			if text == "" {
				if raw, rawErr := sc.args[0].eval(row, rows); rawErr != nil || raw == nil {
					return nil, rawErr
				}
				return "", nil
			}
			return transform(text), nil
		})
		result.nullable = sc.args[0].nullable
		return result, nil
	}
}

func bindSubstr(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string", "integer", "integer"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil || text == "" {
			return nil, err
		}
		start, err := sc.intArg(row, rows, 1)
		if err != nil {
			return nil, err
		}
		end, err := sc.intArg(row, rows, 2)
		if err != nil {
			return nil, err
		}
		return substring(text, start, end), nil
	}), nil
}

func bindSplitComp(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string", "string", "integer"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil || text == "" {
			return nil, err
		}
		delimiter, err := sc.stringArg(row, rows, 1)
		if err != nil {
			return nil, err
		}
		index, err := sc.intArg(row, rows, 2)
		if err != nil {
			return nil, err
		}
		return splitComponent(text, delimiter, index)
	}), nil
}

func bindMaxWidth(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string", "integer"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil || text == "" {
			return nil, err
		}
		width, err := sc.intArg(row, rows, 1)
		if err != nil {
			return nil, err
		}
		return shorten(text, width)
	}), nil
}

func evalGrepMatch(sc *scalarCall, row Row, rows []Row) ([]string, error) {
	pattern, err := sc.stringArg(row, rows, 0)
	if err != nil || pattern == "" {
		return nil, err
	}
	text, err := sc.stringArg(row, rows, 1)
	if err != nil || text == "" {
		return nil, err
	}
	compiled, err := boundedPattern(pattern)
	if err != nil {
		return nil, err
	}
	return compiled.FindStringSubmatch(text), nil
}

func bindGrep(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 2 || sc.args[0].kind != "string" || sc.args[1].kind != "string" {
		return sc.fail("no typed signature for %s", sc.name)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		match, err := evalGrepMatch(sc, row, rows)
		if err != nil || match == nil {
			return nil, err
		}
		return match[0], nil
	}), nil
}

func bindGrepN(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 3 || sc.args[0].kind != "string" || sc.args[1].kind != "string" {
		return sc.fail("no typed signature for %s", sc.name)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		match, err := evalGrepMatch(sc, row, rows)
		if err != nil || match == nil {
			return nil, err
		}
		group, err := sc.intArg(row, rows, 2)
		if err != nil {
			return nil, err
		}
		if group < 0 || group >= len(match) {
			return nil, fmt.Errorf("no such group")
		}
		return match[group], nil
	}), nil
}

func bindSubst(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string", "string", "string"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		pattern, err := sc.stringArg(row, rows, 0)
		if err != nil || pattern == "" {
			return nil, err
		}
		replacement, err := sc.stringArg(row, rows, 1)
		if err != nil {
			return nil, err
		}
		text, err := sc.stringArg(row, rows, 2)
		if err != nil {
			return nil, err
		}
		compiled, err := boundedPattern(pattern)
		if err != nil {
			return nil, err
		}
		// Python's re.sub expands backreferences; Go uses the same $name
		// syntax, so rewriting \1 to $1 keeps the documented behaviour.
		return compiled.ReplaceAllString(text, pythonBackrefs(replacement)), nil
	}), nil
}

func bindRepr(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 1 {
		return sc.fail("repr requires one argument")
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		number, ok := value.(ledger.Decimal)
		if !ok {
			return fmt.Sprint(value), nil
		}
		// repr() of a Decimal keeps the source quantum and sign.
		text := number.String()
		if sc.args[0].text != nil {
			if prompt, promptErr := sc.args[0].text(row, rows); promptErr == nil && prompt != nil {
				text = prompt.(string)
			}
		}
		return "Decimal('" + text + "')", nil
	}), nil
}

// --- Account binders ---

func bindRoot(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 1 || len(sc.args) > 2 || sc.args[0].kind != "string" {
		return sc.fail("root requires an account column")
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil {
			return nil, err
		}
		depth := 1
		if len(sc.args) == 2 {
			depth, err = sc.intArg(row, rows, 1)
			if err != nil {
				return nil, err
			}
		}
		return accountRoot(text, depth), nil
	}), nil
}

func bindAccountTransform(fn func(string) string) scalarBinder {
	return func(sc *scalarCall) (typedExpr, error) {
		if err := sc.expect("string"); err != nil {
			return sc.fail("%v", err)
		}
		return sc.result("string", func(row Row, rows []Row) (any, error) {
			text, err := sc.stringArg(row, rows, 0)
			if err != nil {
				return nil, err
			}
			return fn(text), nil
		}), nil
	}
}

func bindAccountSortKey(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		text, err := sc.stringArg(row, rows, 0)
		if err != nil {
			return nil, err
		}
		return accountSortKey(sc.compiler.context.evaluation.AccountTypes(), text), nil
	}), nil
}

func bindHasAccount(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 1 || sc.args[0].kind != "string" {
		return sc.fail("has_account requires a pattern")
	}
	result := sc.result("bool", func(row Row, rows []Row) (any, error) {
		pattern, err := sc.stringArg(row, rows, 0)
		if err != nil || pattern == "" {
			return nil, err
		}
		compiled, err := boundedPattern(pattern)
		if err != nil {
			return nil, err
		}
		transaction, ok := row["_transaction"].(ledger.Transaction)
		if !ok {
			return false, nil
		}
		for _, posting := range transaction.Postings {
			if compiled.MatchString(posting.Account) {
				return true, nil
			}
		}
		return false, nil
	})
	result.nullable = false
	return result, nil
}

// --- Collection and metadata binders ---

func valueLength(value any) (ledger.Decimal, error) {
	switch typed := value.(type) {
	case string:
		return ledger.NewDecimal(bigRatInt(len([]rune(typed)))), nil
	case stringSet:
		return ledger.NewDecimal(bigRatInt(len(typed))), nil
	case []string:
		return ledger.NewDecimal(bigRatInt(len(typed))), nil
	case listValue:
		return ledger.NewDecimal(bigRatInt(len(typed))), nil
	default:
		return ledger.Decimal{}, fmt.Errorf("no typed signature for length(%T)", value)
	}
}

func bindLength(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 1 {
		return sc.fail("length requires one argument")
	}
	kind := sc.args[0].kind
	if kind != "string" && kind != "set<string>" && kind != "list" {
		return sc.fail("no typed signature for length(%s)", kind)
	}
	result := sc.result("integer", func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		return valueLength(value)
	})
	result.nullable = sc.args[0].nullable
	return result, nil
}

func bindJoinStr(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 1 || sc.args[0].kind != "set<string>" {
		return sc.fail("joinstr requires a set column")
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		return joinStrings(setValues(value)), nil
	}), nil
}

func bindFindFirst(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 2 || sc.args[0].kind != "string" || sc.args[1].kind != "set<string>" {
		return sc.fail("findfirst requires a pattern and a set column")
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		pattern, err := sc.stringArg(row, rows, 0)
		if err != nil || pattern == "" {
			return nil, err
		}
		value, err := sc.args[1].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		return findFirst(pattern, setValues(value))
	}), nil
}

func isEmptyCollection(value any) bool {
	switch typed := value.(type) {
	case inventoryValue:
		return len(typed) == 0
	case stringSet:
		return len(typed) == 0
	case listValue:
		return len(typed) == 0
	default:
		return false
	}
}

func bindEmpty(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 1 || (sc.args[0].kind != "inventory" && sc.args[0].kind != "set<string>" && sc.args[0].kind != "list") {
		return sc.fail("empty requires an inventory or collection")
	}
	return sc.result("bool", func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		return isEmptyCollection(value), nil
	}), nil
}

func bindGetItem(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 2 || len(sc.args) > 3 || sc.args[0].kind != "dictionary" || sc.args[1].kind != "string" {
		return sc.fail("no typed signature for getitem")
	}
	return sc.result("object", func(row Row, rows []Row) (any, error) {
		container, err := sc.args[0].eval(row, rows)
		if err != nil || container == nil {
			return nil, err
		}
		key, err := sc.stringArg(row, rows, 1)
		if err != nil {
			return nil, err
		}
		values, ok := container.(dictionaryValue)
		if !ok {
			return nil, fmt.Errorf("getitem requires a dictionary")
		}
		if value, exists := values[key]; exists {
			return value, nil
		}
		if len(sc.args) == 3 {
			return sc.args[2].eval(row, rows)
		}
		return nil, nil
	}), nil
}

func lookupAccountLifecycleDate(ctx queryContext, account string, closed bool) any {
	state, ok := ctx.accountState(account)
	if !ok {
		return nil
	}
	if closed {
		if state.Closed == nil {
			return nil
		}
		return state.Closed.Raw
	}
	if state.Opened.Raw == "" {
		return nil
	}
	return state.Opened.Raw
}

func bindAccountLifecycleDate(closed bool) scalarBinder {
	return func(sc *scalarCall) (typedExpr, error) {
		if err := sc.expect("string"); err != nil {
			return sc.fail("%v", err)
		}
		return sc.result("date", func(row Row, rows []Row) (any, error) {
			account, err := sc.stringArg(row, rows, 0)
			if err != nil || account == "" {
				return nil, err
			}
			return lookupAccountLifecycleDate(sc.compiler.context, account, closed), nil
		}), nil
	}
}

func evalDirectiveMeta(sc *scalarCall, entry ledger.EntryRecord, row Row, rows []Row) (any, error) {
	scope := directiveMetadata(entry.Directive, entry)
	if len(sc.args) == 1 {
		return metadataDictionary(scope)
	}
	key, err := sc.stringArg(row, rows, 1)
	if err != nil {
		return nil, err
	}
	value, _, err := lookupMetadata(scope, key)
	return value, err
}

func bindOpenMeta(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 1 || len(sc.args) > 2 || sc.args[0].kind != "string" {
		return sc.fail("no typed signature for open_meta")
	}
	kind := "object"
	if len(sc.args) == 1 {
		kind = "dictionary"
	}
	return sc.result(kind, func(row Row, rows []Row) (any, error) {
		account, err := sc.stringArg(row, rows, 0)
		if err != nil || account == "" {
			return nil, err
		}
		entry, ok := sc.compiler.context.openDirective(account)
		if !ok {
			return nil, nil
		}
		return evalDirectiveMeta(sc, entry, row, rows)
	}), nil
}

func bindCommodityMeta(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 1 || len(sc.args) > 2 || sc.args[0].kind != "string" {
		return sc.fail("no typed signature for %s", sc.name)
	}
	kind := "object"
	if len(sc.args) == 1 {
		kind = "dictionary"
	}
	return sc.result(kind, func(row Row, rows []Row) (any, error) {
		currency, err := sc.stringArg(row, rows, 0)
		if err != nil || currency == "" {
			return nil, err
		}
		entry, ok := sc.compiler.context.commodityDirective(currency)
		if !ok {
			return nil, nil
		}
		return evalDirectiveMeta(sc, entry, row, rows)
	}), nil
}

// --- Numeric and math binders ---

func decimalTextHook(eval func(Row, []Row) (any, error)) func(Row, []Row) (any, error) {
	return func(row Row, rows []Row) (any, error) {
		value, err := eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		return value.(ledger.Decimal).String(), nil
	}
}

func bindRound(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 1 || len(sc.args) > 2 || !numericKind(sc.args[0].kind) {
		return sc.fail("no typed signature for round")
	}
	result := sc.result(sc.args[0].kind, func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		number, ok := decimalValue(value)
		if !ok {
			return nil, fmt.Errorf("round requires a number")
		}
		digits := 0
		if len(sc.args) == 2 {
			digits, err = sc.intArg(row, rows, 1)
			if err != nil {
				return nil, err
			}
		}
		return roundDecimal(number, digits), nil
	})
	result.text = decimalTextHook(result.value)
	return result, nil
}

func bindSafeDiv(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 2 || sc.args[0].kind != "decimal" || !numericKind(sc.args[1].kind) {
		return sc.fail("no typed signature for safediv")
	}
	return sc.result("decimal", func(row Row, rows []Row) (any, error) {
		left, err := sc.args[0].eval(row, rows)
		if err != nil || left == nil {
			return nil, err
		}
		right, err := sc.args[1].eval(row, rows)
		if err != nil || right == nil {
			return nil, err
		}
		leftNumber, leftOK := decimalValue(left)
		rightNumber, rightOK := decimalValue(right)
		if !leftOK || !rightOK {
			return nil, fmt.Errorf("safediv requires numbers")
		}
		if rightNumber.IsZero() {
			return ledger.Zero(), nil
		}
		return leftNumber.Quo(rightNumber), nil
	}), nil
}

func negateAmount(amount amountValue) amountValue {
	amount.Number = amount.Number.Neg()
	amount.Text = ""
	return amount
}

func negateAmountLike(value any, name string) (any, error) {
	switch typed := value.(type) {
	case amountValue:
		return negateAmount(typed), nil
	case positionValue:
		typed.Units = negateAmount(typed.Units)
		return typed, nil
	case inventoryValue:
		result := inventoryAccumulator{}
		for _, position := range typed {
			position.Units = negateAmount(position.Units)
			result.add(position)
		}
		return result.value(), nil
	default:
		return nil, fmt.Errorf("%s requires a numeric value", name)
	}
}

func bindNeg(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 1 {
		return sc.fail("neg requires one argument")
	}
	switch sc.args[0].kind {
	case "decimal", "integer":
		result := sc.result(sc.args[0].kind, func(row Row, rows []Row) (any, error) {
			value, err := sc.args[0].eval(row, rows)
			if err != nil || value == nil {
				return nil, err
			}
			return value.(ledger.Decimal).Neg(), nil
		})
		if sc.args[0].kind == "decimal" {
			result.text = decimalTextHook(result.value)
		}
		return result, nil
	case "amount", "position", "inventory":
		return sc.result(sc.args[0].kind, func(row Row, rows []Row) (any, error) {
			value, err := sc.args[0].eval(row, rows)
			if err != nil || value == nil {
				return nil, err
			}
			return negateAmountLike(value, sc.name)
		}), nil
	default:
		return sc.fail("no typed signature for %s(%s)", sc.name, sc.args[0].kind)
	}
}

func scaleAmount(amount amountValue, factor ledger.Decimal) amountValue {
	return amountValue{Number: amount.Number.Mul(factor), Currency: amount.Currency, Text: ""}
}

func scaleAmountLike(value any, factor ledger.Decimal) (any, error) {
	switch typed := value.(type) {
	case amountValue:
		return scaleAmount(typed, factor), nil
	case positionValue:
		typed.Units = scaleAmount(typed.Units, factor)
		return typed, nil
	case inventoryValue:
		result := inventoryAccumulator{}
		for _, position := range typed {
			position.Units = scaleAmount(position.Units, factor)
			result.add(position)
		}
		return result.value(), nil
	default:
		return nil, fmt.Errorf("possign requires a value")
	}
}

func evalPosSignFactor(sc *scalarCall, row Row, rows []Row) (ledger.Decimal, error) {
	account, err := sc.stringArg(row, rows, 1)
	if err != nil || account == "" {
		return ledger.Zero(), err
	}
	sign := accountSign(sc.compiler.context.evaluation.AccountTypes(), account)
	return ledger.NewDecimal(bigRatInt(sign)), nil
}

func evalPosSign(sc *scalarCall, row Row, rows []Row, scalar bool) (any, error) {
	value, err := sc.args[0].eval(row, rows)
	if err != nil || value == nil {
		return nil, err
	}
	factor, err := evalPosSignFactor(sc, row, rows)
	if err != nil {
		return nil, err
	}
	if scalar {
		return value.(ledger.Decimal).Mul(factor), nil
	}
	return scaleAmountLike(value, factor)
}

func bindPosSign(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 2 || sc.args[1].kind != "string" {
		return sc.fail("possign requires a value and an account name")
	}
	switch sc.args[0].kind {
	case "decimal", "integer":
		return sc.result(sc.args[0].kind, func(row Row, rows []Row) (any, error) {
			return evalPosSign(sc, row, rows, true)
		}), nil
	case "amount", "position", "inventory":
		return sc.result(sc.args[0].kind, func(row Row, rows []Row) (any, error) {
			return evalPosSign(sc, row, rows, false)
		}), nil
	default:
		return sc.fail("no typed signature for possign(%s)", sc.args[0].kind)
	}
}

// --- Position, inventory, amount, and price binders ---

func bindGetPrice(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 2 || len(sc.args) > 3 || sc.args[0].kind != "string" || sc.args[1].kind != "string" {
		return sc.fail("no typed signature for getprice")
	}
	return sc.result("decimal", func(row Row, rows []Row) (any, error) {
		base, err := sc.stringArg(row, rows, 0)
		if err != nil || base == "" {
			return nil, err
		}
		quote, err := sc.stringArg(row, rows, 1)
		if err != nil || quote == "" {
			return nil, err
		}
		var date *ledger.Date
		if len(sc.args) == 3 {
			date, err = sc.dateArg(row, rows, 2)
			if err != nil {
				return nil, err
			}
		}
		value, ok := sc.compiler.context.price(strings.ToUpper(base), strings.ToUpper(quote), date)
		if !ok {
			return nil, nil
		}
		return value, nil
	}), nil
}

func convertAmount(ctx queryContext, amount amountValue, target string, date *ledger.Date) (amountValue, error) {
	if strings.EqualFold(amount.Currency, target) {
		return amount, nil
	}
	rate, ok := ctx.price(amount.Currency, target, date)
	if !ok {
		return amountValue{}, fmt.Errorf("no price for %s in %s", amount.Currency, target)
	}
	return amountValue{Number: amount.Number.Mul(rate), Currency: target, Text: ""}, nil
}

func convertValue(ctx queryContext, value any, target string, date *ledger.Date) (any, error) {
	switch typed := value.(type) {
	case amountValue:
		return convertAmount(ctx, typed, target, date)
	case positionValue:
		return convertAmount(ctx, positionCost(typed), target, date)
	case inventoryValue:
		converted := inventoryAccumulator{}
		for _, position := range typed {
			amount, err := convertAmount(ctx, positionCost(position), target, date)
			if err != nil {
				return nil, err
			}
			converted.add(positionValue{Units: amount})
		}
		return converted.value(), nil
	default:
		return nil, fmt.Errorf("convert requires an amount, position, or inventory")
	}
}

func bindConvert(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 2 || len(sc.args) > 3 {
		return sc.fail("no typed signature for convert")
	}
	kind := "amount"
	if sc.args[0].kind == "inventory" {
		kind = "inventory"
	}
	return sc.result(kind, func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		target, err := sc.stringArg(row, rows, 1)
		if err != nil || target == "" {
			return nil, err
		}
		var date *ledger.Date
		if len(sc.args) == 3 {
			date, err = sc.dateArg(row, rows, 2)
			if err != nil {
				return nil, err
			}
		}
		return convertValue(sc.compiler.context, value, target, date)
	}), nil
}

func marketAmount(ctx queryContext, position positionValue, date *ledger.Date) amountValue {
	units := position.Units
	if rate, ok := ctx.price(units.Currency, "USD", date); ok {
		return amountValue{Number: units.Number.Mul(rate), Currency: "USD", Text: ""}
	}
	return units
}

func evalMarketValue(ctx queryContext, value any, date *ledger.Date) (any, error) {
	switch typed := value.(type) {
	case positionValue:
		return marketAmount(ctx, typed, date), nil
	case inventoryValue:
		result := inventoryAccumulator{}
		for _, position := range typed {
			result.add(positionValue{Units: marketAmount(ctx, position, date)})
		}
		return result.value(), nil
	default:
		return nil, fmt.Errorf("value requires a position or inventory")
	}
}

func bindMarketValue(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) < 1 || len(sc.args) > 2 {
		return sc.fail("no typed signature for value")
	}
	kind := "amount"
	if sc.args[0].kind == "inventory" {
		kind = "inventory"
	}
	return sc.result(kind, func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		var date *ledger.Date
		if len(sc.args) == 2 {
			date, err = sc.dateArg(row, rows, 1)
			if err != nil {
				return nil, err
			}
		}
		return evalMarketValue(sc.compiler.context, value, date)
	}), nil
}

func bindOnly(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("string", "inventory"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("amount", func(row Row, rows []Row) (any, error) {
		currency, err := sc.stringArg(row, rows, 0)
		if err != nil || currency == "" {
			return nil, err
		}
		value, err := sc.args[1].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		for _, position := range value.(inventoryValue) {
			if strings.EqualFold(position.Units.Currency, currency) {
				return position.Units, nil
			}
		}
		return nil, fmt.Errorf("inventory has no position in %s", currency)
	}), nil
}

func filterCurrencyValue(value any, currency string) any {
	if position, ok := value.(positionValue); ok {
		if strings.EqualFold(position.Units.Currency, currency) {
			return position
		}
		return positionValue{}
	}
	filtered := inventoryAccumulator{}
	for _, position := range value.(inventoryValue) {
		if strings.EqualFold(position.Units.Currency, currency) {
			filtered.add(position)
		}
	}
	return filtered.value()
}

func bindFilterCurrency(sc *scalarCall) (typedExpr, error) {
	if len(sc.args) != 2 || sc.args[1].kind != "string" {
		return sc.fail("no typed signature for filter_currency")
	}
	if sc.args[0].kind != "inventory" && sc.args[0].kind != "position" {
		return sc.fail("no typed signature for filter_currency(%s)", sc.args[0].kind)
	}
	return sc.result(sc.args[0].kind, func(row Row, rows []Row) (any, error) {
		currency, err := sc.stringArg(row, rows, 1)
		if err != nil || currency == "" {
			return nil, err
		}
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		return filterCurrencyValue(value, currency), nil
	}), nil
}

func bindCommodity(sc *scalarCall) (typedExpr, error) {
	if err := sc.expect("amount"); err != nil {
		return sc.fail("%v", err)
	}
	return sc.result("string", func(row Row, rows []Row) (any, error) {
		value, err := sc.args[0].eval(row, rows)
		if err != nil || value == nil {
			return nil, err
		}
		return value.(amountValue).Currency, nil
	}), nil
}

// --- Shared value helpers ---

func setValues(value any) []string {
	switch typed := value.(type) {
	case stringSet:
		return []string(typed)
	case []string:
		return typed
	case listValue:
		result := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := item.(string); ok {
				result = append(result, text)
			}
		}
		return result
	default:
		return nil
	}
}

func pythonBackrefs(replacement string) string {
	var builder strings.Builder
	for i := 0; i < len(replacement); i++ {
		if replacement[i] == '\\' && i+1 < len(replacement) && replacement[i+1] >= '0' && replacement[i+1] <= '9' {
			builder.WriteByte('$')
			continue
		}
		builder.WriteByte(replacement[i])
	}
	return builder.String()
}

// strftimeLayout converts the small set of strftime directives parse_date
// accepts into a Go layout. Unknown directives are passed through literally so
// a malformed style fails instead of silently matching.
func strftimeLayout(format string) string {
	replacer := strings.NewReplacer("%Y", "2006", "%y", "06", "%m", "01", "%d", "02", "%H", "15", "%M", "04", "%S", "05")
	return replacer.Replace(format)
}
