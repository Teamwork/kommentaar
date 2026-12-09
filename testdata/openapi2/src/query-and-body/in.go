package req

// filter docs.
type filter struct {
	Name string `query:"qname" json:"name"`
}

// GET /path
//
// Query: filter
// Response 200: filter
