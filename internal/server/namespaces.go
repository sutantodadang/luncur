package server

import "github.com/sutantodadang/luncur/internal/store"

// addonNamespace resolves the Kubernetes namespace an addon's pod runs in.
func (s *server) addonNamespace(ad store.Addon) (string, error) {
	if ad.EnvironmentID != 0 {
		env, err := s.st.GetEnvironmentByID(ad.EnvironmentID)
		if err != nil {
			return "", err
		}
		return env.Namespace, nil
	}
	p, err := s.st.GetProjectByID(ad.ProjectID)
	if err != nil {
		return "", err
	}
	return p.Namespace, nil
}

// appNamespace resolves the Kubernetes namespace an app's objects live in.
func (s *server) appNamespace(a store.App) (string, error) {
	if a.EnvironmentID != 0 {
		env, err := s.st.GetEnvironmentByID(a.EnvironmentID)
		if err != nil {
			return "", err
		}
		return env.Namespace, nil
	}
	p, err := s.st.GetProjectByID(a.ProjectID)
	if err != nil {
		return "", err
	}
	return p.Namespace, nil
}

// appEnvironment resolves the environment an app lives in.
func (s *server) appEnvironment(a store.App) (store.Environment, error) {
	if a.EnvironmentID != 0 {
		return s.st.GetEnvironmentByID(a.EnvironmentID)
	}
	p, err := s.st.GetProjectByID(a.ProjectID)
	if err != nil {
		return store.Environment{}, err
	}
	return store.Environment{ProjectID: p.ID, Namespace: p.Namespace}, nil
}
