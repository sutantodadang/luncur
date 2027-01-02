package nativemigration

import "fmt"

// RuntimeIndex is an immutable lookup from legacy source identity to the
// reviewed native Application target.
type RuntimeIndex struct {
	bySource map[string]Status
}

func NewRuntimeIndex(statuses []Status) (RuntimeIndex, error) {
	return BuildRuntimeIndex(statuses)
}

func BuildRuntimeIndex(statuses []Status) (RuntimeIndex, error) {
	idx := RuntimeIndex{bySource: make(map[string]Status, len(statuses))}
	for _, st := range statuses {
		if st.Source == "" {
			continue
		}
		if _, exists := idx.bySource[st.Source]; exists {
			return RuntimeIndex{}, fmt.Errorf("ambiguous native source mapping %s", st.Source)
		}
		idx.bySource[st.Source] = st
	}
	return idx, nil
}

func (i RuntimeIndex) Lookup(source string) (Status, bool) {
	st, ok := i.bySource[source]
	return st, ok
}

func (i RuntimeIndex) Len() int {
	if i.bySource == nil {
		return 0
	}
	return len(i.bySource)
}
