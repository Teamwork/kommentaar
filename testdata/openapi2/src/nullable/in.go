package nullable

type resp struct {
	// Middle name. {nullable}
	Middle *string `json:"middle"`
	Last   string  `json:"last"`
	Nested struct {
		// Nickname. {nullable}
		Nickname *string `json:"nickname"`
	} `json:"nested"`
	// List of names. {nullable}
	List []string `json:"list"`
}

// GET /path
//
// Response 200: resp
