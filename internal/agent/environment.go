package agent

// RepositoryEnvironmentPolicy lets an adapter refuse a variable whose
// override would break its login recovery or another adapter invariant.
// It receives only the name; values must not appear in diagnostics.
type RepositoryEnvironmentPolicy interface {
	CheckRepositoryVariable(name string) error
}

// CheckRepositoryVariable checks an adapter's repository environment policy.
// An adapter without a policy accepts any config-validated variable.
func CheckRepositoryVariable(a Adapter, name string) error {
	if p, ok := a.(RepositoryEnvironmentPolicy); ok {
		return p.CheckRepositoryVariable(name)
	}
	return nil
}
