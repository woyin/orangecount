// Copyright 2026 OrangeCount contributors
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at http://www.apache.org/licenses/LICENSE-2.0

package authoring

// PriceEntry builds the structured entry for one dated price directive.
func PriceEntry(date, base, rate, quoteCurrency string) Entry {
	return Entry{Type: "price", Date: date, Currency: base, Amount: rate, QuoteCurrency: quoteCurrency}
}
