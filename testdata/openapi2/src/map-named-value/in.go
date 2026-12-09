package req

type state string

type resp struct {
	States map[string]state `json:"states"`
}

// GET /path
//
// Response 200: resp
