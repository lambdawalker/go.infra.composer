package wizardweb

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

type DeploymentDirectory struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Path        string `json:"path"`
	Description string `json:"description"`
}

func (s *Session) SetDeploymentDirectories(directories []DeploymentDirectory) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.view.Folders = slices.Clone(directories)
	s.view.Revision++
}

func (s *Session) deploymentDirectory(environment, id string) (string, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.vaultLocked() || s.view.Environment != environment {
		return "", http.StatusConflict
	}
	for _, directory := range s.view.Folders {
		if directory.ID == id && filepath.IsAbs(directory.Path) {
			return directory.Path, http.StatusOK
		}
	}
	return "", http.StatusNotFound
}

func (s *Session) openDeploymentDirectory(w http.ResponseWriter, r *http.Request) {
	var request struct {
		ID          string `json:"id"`
		Environment string `json:"environment"`
	}
	if !decodeReply(w, r, &request) || request.ID == "" {
		http.Error(w, "Invalid folder request.", http.StatusBadRequest)
		return
	}
	path, status := s.deploymentDirectory(request.Environment, request.ID)
	if status == http.StatusConflict {
		http.Error(w, "The wizard is locked or the selected environment has changed.", status)
		return
	}
	if status != http.StatusOK {
		http.Error(w, "This folder is unavailable for the selected environment.", status)
		return
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		http.Error(w, "This folder hasn’t been created yet.", http.StatusNotFound)
		return
	}
	if err != nil || !info.IsDir() {
		http.Error(w, "This path is not an accessible folder.", http.StatusUnprocessableEntity)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	if !desktopSession(ctx) {
		http.Error(w, "The wizard is running without a desktop session. Open the shown path on the machine running the wizard.", http.StatusServiceUnavailable)
		return
	}
	if err := openNativeDirectory(ctx, path); err != nil {
		http.Error(w, "Couldn’t open the folder. Open the shown path in your file manager.", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
