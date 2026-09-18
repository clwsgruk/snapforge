package classifierstats

// Query uses inclusive From and exclusive To UTC timestamps. AsOf is a database
// high-water mark, so inserts cannot change a paginated result set.
type Query struct {
	Repository, Classifier, Disposition, Role, Origin, Producer string
	From, To                                                    string
	AsOf                                                        int64
	Cursor                                                      int64
	Limit                                                       int
}

// Row combines a match and its immutable evaluation coordinates.
type Row struct {
	Match
	Attempt        Attempt `json:"attempt"`
	EvaluationID   string  `json:"evaluation_id"`
	PolicyRevision string  `json:"policy_revision"`
	Origin         string  `json:"origin"`
	Complete       bool    `json:"complete"`
	RecordedAt     string  `json:"recorded_at"`
}

// Page contains a stable descending-ID cursor, shared with the overview.
type Page struct {
	Items      []Row `json:"items"`
	NextCursor int64 `json:"next_cursor"`
	AsOf       int64 `json:"as_of"`
}

// Group reports additive matches and distinct job attempts separately.
type Group struct {
	Key     string `json:"key"`
	Matches int    `json:"matches"`
	Jobs    int    `json:"jobs"`
}

// Overview describes the filtered canonical population and coverage limitations.
type Overview struct {
	Health           Health     `json:"health"`
	AsOf             int64      `json:"as_of"`
	Matches          int        `json:"matches"`
	Jobs             int        `json:"jobs"`
	Repositories     int        `json:"repositories"`
	Incomplete       int        `json:"incomplete"`
	Days             []Group    `json:"days"`
	Classifiers      []Group    `json:"classifiers"`
	RepositoryFacets []string   `json:"repository_facets"`
	ClassifierFacets []string   `json:"classifier_facets"`
	Policies         []Group    `json:"policies"`
	Coverage         []Coverage `json:"coverage"`
}

// Detail includes the selected match, siblings, and evaluation history.
type Detail struct {
	MatchID    int64        `json:"match_id"`
	Evaluation Evaluation   `json:"evaluation"`
	History    []Evaluation `json:"history"`
}

// Health describes evidence outside the matched population. Its filters are
// repository, time and origin; a classifier cannot filter an unmatched job.
type Health struct {
	UnmatchedJobs     int          `json:"unmatched_jobs"`
	ExcludedJobs      int          `json:"excluded_jobs"`
	FailedEvaluations int          `json:"failed_evaluations"`
	RecentErrors      []Evaluation `json:"recent_errors"`
}
