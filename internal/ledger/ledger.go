package ledger

// Head identifies the refs/heads/data commit a reduction is based on.
type Head struct {
	CommitSHA string
	TreeSHA   string
}

// Record is one file written to the data branch, at a path chosen by the
// reducer rather than by the producer of an event.
type Record struct {
	Path    string
	Content []byte
}
