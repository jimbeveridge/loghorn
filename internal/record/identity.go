package record

// Identity attributes loghorn stamps on a run's records: the machine, and the
// git checkout the run started in.
const (
	AttrHost   = "host.name"
	AttrRepo   = "vcs.repository.url.full"
	AttrBranch = "vcs.ref.head.name"
	AttrCommit = "vcs.ref.head.revision"
)

// Identity returns the string value of attr in fields, read resource first as
// PromotedOf does: otel.resource.<attr>, else <attr>, else "". A value that is
// not a string, or is empty, counts as absent.
func Identity(fields map[string]any, attr string) string {
	for _, k := range []string{"otel.resource." + attr, attr} {
		if s, _ := fields[k].(string); s != "" {
			return s
		}
	}
	return ""
}
