// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package ledger

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"strconv"
	"strings"
)

const (
	// maxInlineScale bounds the inline decimal scale: 10^12 still fits int64.
	maxInlineScale = 12
	// maxLazyPrecision bounds the recorded decimal quantum (int16 range).
	maxLazyPrecision = math.MaxInt16
)

// pow10 holds 10^0..10^12 for the inline decimal fast path.
var pow10 = [maxInlineScale + 1]int64{
	1, 10, 100, 1000, 10000, 100000, 1000000, 10000000, 100000000, 1000000000,
	10000000000, 100000000000, 1000000000000,
}

var (
	// zeroRat is a package-level read-only zero rational. Never mutate it.
	zeroRat = new(big.Rat)
	bigOne  = big.NewInt(1)
	bigTwo  = big.NewInt(2)
	bigFive = big.NewInt(5)
	bigTen  = big.NewInt(10)
)

// Decimal is an immutable exact rational used for ledger arithmetic. Beancount
// numbers are decimal, but rational storage avoids floating-point rounding at
// every intermediate step; String preserves a terminating decimal whenever
// one exists and otherwise emits a deterministic fraction.
//
// The overwhelmingly common case - a finite decimal with at most 12 fractional
// digits whose unscaled value fits in int64 - is stored inline as
// unscaled/10^scale and never allocates. Any other value (non-terminating
// fractions, huge magnitudes) keeps an exact *big.Rat, so semantics never
// depend on which representation is used.
type Decimal struct {
	rat *big.Rat // non-nil only when the value cannot be stored inline

	// Inline fast path, valid when rat == nil:
	//   value = unscaled / 10^scale
	// with scale in 0..12, trailing decimal zeros removed and
	// unscaled != math.MinInt64, so the representation is canonical.
	unscaled int64
	scale    int8

	// decimalText is an explicit representation recorded from source text.
	// It is presentation only and excluded from equality and JSON.
	decimalText string

	// Lazy precision: the decimal quantum requested by the last arithmetic
	// operation. The text is only materialized when a representation is asked
	// for, and only if it reproduces the exact rational.
	prec    int16
	hasPrec bool
}

// Zero returns the additive identity, safe to use without construction.
func Zero() Decimal { return Decimal{} }

// NewDecimal wraps a big.Rat, copying it; nil yields Zero.
func NewDecimal(r *big.Rat) Decimal {
	if r == nil {
		return Zero()
	}
	if inline, ok := inlineFromRat(r); ok {
		return inline
	}
	return Decimal{rat: new(big.Rat).Set(r)}
}

// DecimalFromNumber converts a parsed Number literal into a Decimal.
func DecimalFromNumber(number Number) Decimal {
	value := NewDecimal(number.Rat)
	value.decimalText = number.Raw
	if number.DecimalText != "" {
		if represented, err := ParseDecimal(number.DecimalText); err == nil && represented.Equal(value) {
			value.decimalText = number.DecimalText
		}
	}
	return value
}

// ParseDecimal parses source text (commas allowed) into an exact Decimal.
func ParseDecimal(raw string) (Decimal, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, ",", ""))
	if raw == "" {
		return Zero(), fmt.Errorf("empty decimal")
	}
	if inline, ok := parseInline(raw); ok {
		return inline, nil
	}
	rat, ok := new(big.Rat).SetString(raw)
	if !ok {
		return Zero(), fmt.Errorf("invalid decimal %q", raw)
	}
	return decimalFromRat(rat), nil
}

// Rat returns a defensive copy of the underlying rational.
func (d Decimal) Rat() *big.Rat {
	return new(big.Rat).Set(d.rawRat())
}

// rawRat returns a read-only view of the rational value. Callers must never
// mutate the result; it may alias d.rat or the package-level zeroRat. Inline
// values materialize a temporary big.Rat (rare: only mixed big/inline paths).
func (d Decimal) rawRat() *big.Rat {
	if d.rat != nil {
		return d.rat
	}
	if d.unscaled == 0 {
		return zeroRat
	}
	if d.scale == 0 {
		return new(big.Rat).SetInt64(d.unscaled)
	}
	return new(big.Rat).SetFrac64(d.unscaled, pow10[d.scale])
}

// IsZero reports whether the value equals zero.
func (d Decimal) IsZero() bool {
	if d.rat == nil {
		return d.unscaled == 0
	}
	return d.rat.Sign() == 0
}

// Sign reports -1, 0, or +1 for negative, zero, and positive values.
func (d Decimal) Sign() int {
	if d.rat == nil {
		switch {
		case d.unscaled < 0:
			return -1
		case d.unscaled > 0:
			return 1
		}
		return 0
	}
	return d.rat.Sign()
}

// Add returns the exact sum; receivers are never mutated.
func (d Decimal) Add(other Decimal) Decimal {
	scale := max(d.representationScale(), other.representationScale())
	if d.rat == nil && other.rat == nil {
		if sum, ok := addInline(d, other); ok {
			return withPrecision(sum, scale)
		}
	}
	return withPrecision(decimalFromRat(new(big.Rat).Add(d.rawRat(), other.rawRat())), scale)
}

// Sub returns the exact difference.
func (d Decimal) Sub(other Decimal) Decimal {
	scale := max(d.representationScale(), other.representationScale())
	if d.rat == nil && other.rat == nil {
		if diff, ok := subInline(d, other); ok {
			return withPrecision(diff, scale)
		}
	}
	return withPrecision(decimalFromRat(new(big.Rat).Sub(d.rawRat(), other.rawRat())), scale)
}

// Mul returns the exact product.
func (d Decimal) Mul(other Decimal) Decimal {
	scale := d.representationScale() + other.representationScale()
	if d.rat == nil && other.rat == nil {
		if product, ok := mulInline(d, other); ok {
			return withPrecision(product, scale)
		}
	}
	return withPrecision(decimalFromRat(new(big.Rat).Mul(d.rawRat(), other.rawRat())), scale)
}

// Quo returns the exact quotient; division by zero follows big.Rat semantics.
func (d Decimal) Quo(other Decimal) Decimal {
	scale := max(0, d.representationScale()-other.representationScale())
	if d.rat == nil && other.rat == nil {
		if quotient, ok := quoInline(d, other); ok {
			return withPrecision(quotient, scale)
		}
	}
	return withPrecision(decimalFromRat(new(big.Rat).Quo(d.rawRat(), other.rawRat())), scale)
}

// Neg returns the additive inverse.
func (d Decimal) Neg() Decimal {
	scale := d.representationScale()
	if d.rat == nil {
		if d.unscaled == 0 {
			return withPrecision(Decimal{}, scale)
		}
		return withPrecision(Decimal{unscaled: -d.unscaled, scale: d.scale}, scale)
	}
	return withPrecision(decimalFromRat(new(big.Rat).Neg(d.rat)), scale)
}

// representationScale returns the decimal quantum recorded for the value: the
// explicit source text when present, otherwise the lazily recorded precision
// when it reproduces the exact rational.
func (d Decimal) representationScale() int {
	if text := d.decimalText; text != "" {
		return textScale(text)
	}
	if !d.hasPrec {
		return 0
	}
	scale, ok := d.valueTerminatingScale()
	if !ok || scale > int(d.prec) {
		return 0
	}
	return int(d.prec)
}

func textScale(text string) int {
	if strings.ContainsAny(text, "/eE") {
		return 0
	}
	if at := strings.IndexByte(text, '.'); at >= 0 {
		return len(text) - at - 1
	}
	return 0
}

// valueTerminatingScale reports the minimal decimal scale of the value, if it
// is a terminating decimal at all.
func (d Decimal) valueTerminatingScale() (int, bool) {
	if d.rat == nil {
		// Inline values are normalized, so the stored scale is minimal.
		return int(d.scale), true
	}
	return terminatingScale(d.rat.Denom())
}

// withPrecision records the requested quantum lazily. The text is never
// materialized here, so arithmetic stays allocation free; it is produced on
// demand by text() and only when it exactly represents the value.
// This never rounds a balance, cost, residual or AVERAGE rational.
func withPrecision(value Decimal, scale int) Decimal {
	if scale < 0 {
		scale = 0
	}
	if scale > maxLazyPrecision {
		scale = maxLazyPrecision
	}
	value.prec = int16(scale)
	value.hasPrec = true
	return value
}

// text returns the recorded decimal representation, or "" when the value has
// no exact representation at the recorded quantum.
func (d Decimal) text() string {
	if d.decimalText != "" {
		return d.decimalText
	}
	if !d.hasPrec {
		return ""
	}
	scale, ok := d.valueTerminatingScale()
	if !ok || scale > int(d.prec) {
		return ""
	}
	return d.floatString(int(d.prec))
}

// Cmp compares magnitudes: -1, 0, or +1.
func (d Decimal) Cmp(other Decimal) int {
	if d.rat == nil && other.rat == nil {
		if d.scale == other.scale {
			return cmpInt64(d.unscaled, other.unscaled)
		}
		if a, b, ok := alignInline(d, other); ok {
			return cmpInt64(a, b)
		}
	}
	return d.rawRat().Cmp(other.rawRat())
}

// Equal reports exact equality.
func (d Decimal) Equal(other Decimal) bool {
	if d.rat == nil && other.rat == nil {
		// Inline values are canonical, so the fields decide equality.
		return d.scale == other.scale && d.unscaled == other.unscaled
	}
	return d.Cmp(other) == 0
}

// String formats the decimal without rounding, using a terminating decimal representation or exact fraction.
func (d Decimal) String() string {
	if d.rat == nil {
		if d.unscaled == 0 {
			return "0"
		}
		return d.floatString(int(d.scale))
	}
	r := d.rat
	if r.Sign() == 0 {
		return "0"
	}
	// big.Rat.FloatString is deterministic. Choose enough places for the
	// decimal inputs accepted by the parser while falling back to a fraction
	// for non-terminating values rather than silently rounding.
	if decimalScale, ok := terminatingScale(r.Denom()); ok {
		return r.FloatString(decimalScale)
	}
	return r.RatString()
}

// floatString renders the value with exactly prec fractional digits. prec must
// be at least the value's terminating scale so no rounding can occur.
func (d Decimal) floatString(prec int) string {
	if d.rat != nil {
		return d.rat.FloatString(prec)
	}
	if d.scale == 0 {
		if prec <= 0 {
			return strconv.FormatInt(d.unscaled, 10)
		}
		var b strings.Builder
		b.Grow(24 + prec)
		b.WriteString(strconv.FormatInt(d.unscaled, 10))
		b.WriteByte('.')
		for i := 0; i < prec; i++ {
			b.WriteByte('0')
		}
		return b.String()
	}
	neg := d.unscaled < 0
	digits := strconv.FormatUint(absUint64(d.unscaled), 10)
	scale := int(d.scale)
	var b strings.Builder
	b.Grow(len(digits) + prec + 3)
	if neg {
		b.WriteByte('-')
	}
	if len(digits) <= scale {
		b.WriteString("0.")
		for i := 0; i < scale-len(digits); i++ {
			b.WriteByte('0')
		}
		b.WriteString(digits)
	} else {
		b.WriteString(digits[:len(digits)-scale])
		b.WriteByte('.')
		b.WriteString(digits[len(digits)-scale:])
	}
	for i := scale; i < prec; i++ {
		b.WriteByte('0')
	}
	return b.String()
}

// MarshalJSON keeps exact decimal values lossless in API and report payloads.
// Numbers that are not terminating decimals are encoded as strings containing
// their canonical fraction instead of being rounded through a JSON float.
func (d Decimal) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.String())
}

// decimalFromRat converts a freshly built rational into a Decimal, using the
// inline fast path whenever the value is exactly representable there. It takes
// ownership of r.
func decimalFromRat(r *big.Rat) Decimal {
	if inline, ok := inlineFromRat(r); ok {
		return inline
	}
	return Decimal{rat: r}
}

// inlineFromRat reports whether r is an exact finite decimal that fits the
// inline representation. It never rounds: on any doubt it returns false.
func inlineFromRat(r *big.Rat) (Decimal, bool) {
	den := r.Denom()
	if !den.IsInt64() {
		return Decimal{}, false
	}
	dv := den.Int64()
	if dv <= 0 {
		return Decimal{}, false
	}
	scale, ok := terminatingScaleUint64(uint64(dv))
	if !ok || scale > maxInlineScale {
		return Decimal{}, false
	}
	num := r.Num()
	if !num.IsInt64() {
		return Decimal{}, false
	}
	nv := num.Int64()
	if nv == math.MinInt64 {
		return Decimal{}, false
	}
	if scale == 0 {
		return normalizeInline(nv, 0), true
	}
	scaled, ok := mulInt64(nv, pow10[scale]/dv)
	if !ok {
		return Decimal{}, false
	}
	return normalizeInline(scaled, scale), true
}

// normalizeInline builds the canonical inline Decimal for unscaled/10^scale,
// falling back to an exact big.Rat when the value does not fit.
func normalizeInline(unscaled int64, scale int) Decimal {
	if unscaled == 0 {
		return Decimal{}
	}
	for scale > 0 && unscaled%10 == 0 {
		unscaled /= 10
		scale--
	}
	if scale <= maxInlineScale && unscaled != math.MinInt64 {
		return Decimal{unscaled: unscaled, scale: int8(scale)}
	}
	if scale < 0 {
		scale = 0
	}
	return Decimal{rat: new(big.Rat).SetFrac(big.NewInt(unscaled), new(big.Int).Exp(bigTen, big.NewInt(int64(scale)), nil))}
}

// parseInline parses a plain decimal literal (optional sign, digits and at
// most one dot) that fits the inline representation. Anything else - exponents,
// fractions, huge magnitudes - returns false so the caller uses big.Rat.
func parseInline(raw string) (Decimal, bool) {
	if raw == "" {
		return Decimal{}, false
	}
	i := 0
	neg := false
	switch raw[0] {
	case '+':
		i = 1
	case '-':
		neg = true
		i = 1
	}
	if i >= len(raw) {
		return Decimal{}, false
	}
	var unscaled int64
	digits, scale := 0, 0
	seenDot := false
	for ; i < len(raw); i++ {
		c := raw[i]
		if c == '.' {
			if seenDot {
				return Decimal{}, false
			}
			seenDot = true
			continue
		}
		if c < '0' || c > '9' {
			return Decimal{}, false
		}
		digit := int64(c - '0')
		if unscaled > (math.MaxInt64-digit)/10 {
			return Decimal{}, false
		}
		unscaled = unscaled*10 + digit
		digits++
		if seenDot {
			scale++
		}
	}
	if digits == 0 || scale > maxInlineScale {
		return Decimal{}, false
	}
	if neg {
		unscaled = -unscaled
	}
	return normalizeInline(unscaled, scale), true
}

// alignInline scales both inline values to a common decimal scale. It reports
// false when the aligned values would overflow int64.
func alignInline(a, b Decimal) (int64, int64, bool) {
	scale := a.scale
	if b.scale > scale {
		scale = b.scale
	}
	av, ok := mulPow10(a.unscaled, int(scale-a.scale))
	if !ok {
		return 0, 0, false
	}
	bv, ok := mulPow10(b.unscaled, int(scale-b.scale))
	if !ok {
		return 0, 0, false
	}
	return av, bv, true
}

func addInline(a, b Decimal) (Decimal, bool) {
	scale := a.scale
	if b.scale > scale {
		scale = b.scale
	}
	av, bv, ok := alignInline(a, b)
	if !ok {
		return Decimal{}, false
	}
	sum, ok := addInt64(av, bv)
	if !ok || sum == math.MinInt64 {
		return Decimal{}, false
	}
	return normalizeInline(sum, int(scale)), true
}

func subInline(a, b Decimal) (Decimal, bool) {
	scale := a.scale
	if b.scale > scale {
		scale = b.scale
	}
	av, bv, ok := alignInline(a, b)
	if !ok {
		return Decimal{}, false
	}
	diff, ok := subInt64(av, bv)
	if !ok || diff == math.MinInt64 {
		return Decimal{}, false
	}
	return normalizeInline(diff, int(scale)), true
}

func mulInline(a, b Decimal) (Decimal, bool) {
	product, ok := mulInt64(a.unscaled, b.unscaled)
	if !ok {
		return Decimal{}, false
	}
	return normalizeInline(product, int(a.scale)+int(b.scale)), true
}

// quoInline divides two inline values exactly. It only succeeds when the
// quotient is itself a finite decimal that fits inline; non-terminating or
// oversized results fall back to big.Rat. Division by zero returns false so
// the big.Rat path raises the usual panic.
func quoInline(a, b Decimal) (Decimal, bool) {
	if b.unscaled == 0 {
		return Decimal{}, false
	}
	if a.unscaled == 0 {
		return Decimal{}, true
	}
	num, den := a.unscaled, b.unscaled
	if g := gcdUint64(absUint64(num), absUint64(den)); g > 1 {
		num /= int64(g)
		den /= int64(g)
	}
	if den < 0 {
		num = -num
	}
	mag := absUint64(den)
	twos, fives := 0, 0
	for mag%2 == 0 {
		mag /= 2
		twos++
	}
	for mag%5 == 0 {
		mag /= 5
		fives++
	}
	if mag != 1 {
		return Decimal{}, false
	}
	common := twos
	if fives > common {
		common = fives
	}
	for i := 0; i < common-twos; i++ {
		var ok bool
		if num, ok = mulInt64(num, 2); !ok {
			return Decimal{}, false
		}
	}
	for i := 0; i < common-fives; i++ {
		var ok bool
		if num, ok = mulInt64(num, 5); !ok {
			return Decimal{}, false
		}
	}
	// value = (num/den) * 10^(b.scale-a.scale) = num' / 10^(common + a.scale - b.scale)
	scale := int(a.scale) - int(b.scale) + common
	if scale < 0 {
		var ok bool
		if num, ok = mulPow10(num, -scale); !ok {
			return Decimal{}, false
		}
		scale = 0
	}
	return normalizeInline(num, scale), true
}

func cmpInt64(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// absUint64 returns |v| as uint64; it is correct for math.MinInt64 as well.
func absUint64(v int64) uint64 {
	if v < 0 {
		return -uint64(v)
	}
	return uint64(v)
}

func addInt64(a, b int64) (int64, bool) {
	sum := a + b
	if (a > 0 && b > 0 && sum < 0) || (a < 0 && b < 0 && sum >= 0) {
		return 0, false
	}
	return sum, true
}

func subInt64(a, b int64) (int64, bool) {
	diff := a - b
	if (a >= 0 && b < 0 && diff < 0) || (a < 0 && b > 0 && diff >= 0) {
		return 0, false
	}
	return diff, true
}

func mulInt64(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	hi, lo := bits.Mul64(absUint64(a), absUint64(b))
	if hi != 0 || lo > math.MaxInt64 {
		return 0, false
	}
	product := int64(lo)
	if (a < 0) != (b < 0) {
		product = -product
	}
	return product, true
}

// mulPow10 multiplies v by 10^places (0 <= places <= maxInlineScale) and
// reports false on overflow.
func mulPow10(v int64, places int) (int64, bool) {
	if places <= 0 || v == 0 {
		return v, true
	}
	if places > maxInlineScale {
		return 0, false
	}
	factor := pow10[places]
	if v > math.MaxInt64/factor || v < math.MinInt64/factor {
		return 0, false
	}
	return v * factor, true
}

func gcdUint64(a, b uint64) uint64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// terminatingScale reports the minimal number of decimal places needed to
// write denom's reciprocal exactly, if denom only has factors 2 and 5.
func terminatingScale(denom *big.Int) (int, bool) {
	if denom == nil || denom.Sign() == 0 {
		return 0, false
	}
	if denom.IsInt64() {
		if value := denom.Int64(); value > 0 {
			return terminatingScaleUint64(uint64(value))
		}
	}
	d := new(big.Int).Set(denom)
	mod := new(big.Int)
	scale, fiveScale := 0, 0
	for mod.Mod(d, bigTwo).Sign() == 0 {
		d.Div(d, bigTwo)
		scale++
	}
	for mod.Mod(d, bigFive).Sign() == 0 {
		d.Div(d, bigFive)
		fiveScale++
	}
	if d.Cmp(bigOne) != 0 {
		return 0, false
	}
	if fiveScale > scale {
		scale = fiveScale
	}
	return scale, true
}

// terminatingScaleUint64 is the allocation-free form of terminatingScale for
// denominators that fit uint64. It returns 0, true for 1.
func terminatingScaleUint64(denom uint64) (int, bool) {
	if denom == 0 {
		return 0, false
	}
	twos := bits.TrailingZeros64(denom)
	rest := denom >> twos
	fives := 0
	for rest%5 == 0 {
		rest /= 5
		fives++
	}
	if rest != 1 {
		return 0, false
	}
	if fives > twos {
		return fives, true
	}
	return twos, true
}
