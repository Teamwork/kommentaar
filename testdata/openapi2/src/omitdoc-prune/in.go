package omitdoc

type secret struct {
	Key string `json:"key"`
}

type resp struct {
	ID int `json:"id"`
	// Internal is not documented. {omitdoc}
	Internal secret `json:"internal"`
}

// GET /path
//
// Response 200: resp
