package params

type P struct {
	// Slug of the thing.
	Slug string `path:"slug"`
	// ID of the thing. {omitdoc}
	ID int `path:"id"`
}

type Q struct {
	// B is first. {required}
	B string `query:"b"`
	A int    `query:"a"`
	// Skip is not a parameter.
	Skip string `query:"-"`
	// Hidden is not documented. {omitdoc}
	Hidden string `query:"hidden"`
}
