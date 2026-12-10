package path

import "map-types-flags/other"

type NullableInt struct {
	Value int64
	Null  bool
	Set   bool
}

type NullableString struct {
	Value string
	Null  bool
	Set   bool
}

type OptionalString struct {
	Value string
}

type NullableDay struct {
	Value string
}

type PlainString struct {
	Value string
}

type a struct {
	Count NullableInt `json:"count"`
	// Pinned by a doc tag. {required}
	Pinned  NullableInt     `json:"pinned"`
	Name    NullableString  `json:"name"`
	Opt     OptionalString  `json:"opt"`
	Plain   PlainString     `json:"plain"`
	Counts  []NullableInt   `json:"counts"`
	Pointer *NullableString `json:"pointer"`
	Other   other.Nullable  `json:"other"`
	// Tagged by doc tags. {optional} {nullable}
	Tagged PlainString `json:"tagged"`
	Day    NullableDay `json:"day"`
}

// POST /path
//
// Request body: a
// Response 200: a
