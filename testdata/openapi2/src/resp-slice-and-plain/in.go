package req

// resp docs.
type resp struct {
	Foo string `json:"foo"`
}

// GET /one
//
// Response 200: resp

// GET /many
//
// Response 200: []resp
