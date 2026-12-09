package qnested

type inner struct {
	A string `query:"a" json:"jsonA"`
}

type q struct {
	In inner `query:"in"`
}

type resp struct {
	In inner `json:"in"`
}

// GET /path
//
// Query: q
// Response 200: resp
