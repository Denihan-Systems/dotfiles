package client

// Present empty text and JSON null are both distinct from a missing value.
type value struct {
	text    string
	present bool
}

func (v value) matches(base string) bool {
	if !v.present {
		return base == ""
	}
	return digest([]byte(v.text)) == base
}

// Whole files, tracking rules and ordinary settings require explicit recovery
// after disappearance. Only selected settings in an existing file may reset.
func reconcile(base string, local, remote value, reset bool) string {
	switch {
	case !local.present && !remote.present:
		return "absent"
	case !reset && base != "" && !local.present:
		return "missing"
	case !reset && base != "" && !remote.present:
		return "removed"
	case local == remote:
		return "equal"
	case local.matches(base):
		return "incoming"
	case remote.matches(base):
		return "outgoing"
	case base == "" && !reset:
		return "preexisting"
	default:
		return "conflict"
	}
}

func direction(base, l string, hasL bool, r string, hasR bool) string {
	return reconcile(base, value{l, hasL}, value{r, hasR}, false)
}
