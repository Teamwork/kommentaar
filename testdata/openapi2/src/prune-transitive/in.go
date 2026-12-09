package prune

type leaf struct {
	B string `json:"b"`
}

type inner struct {
	L leaf `json:"l"`
}

type q struct {
	In inner `query:"in"`
}

type resp struct {
	C string `json:"c"`
}

// GET /path
//
// Query: q
// Response 200: resp
