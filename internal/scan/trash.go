package scan

import (
	"fmt"
	"os/exec"
	"runtime"
)

// TrashAvailable reports whether this platform has a supported trash mechanism.
func TrashAvailable() bool {
	switch runtime.GOOS {
	case "darwin":
		return true // osascript is always present; `trash` is a bonus
	case "linux":
		if p, _ := exec.LookPath("gio"); p != "" {
			return true
		}
		if p, _ := exec.LookPath("trash-put"); p != "" {
			return true
		}
		return false
	default:
		return false
	}
}

// Trash moves a worktree to the OS trash instead of deleting it, then prunes
// the now-dangling worktree admin entry. Unlike Remove this is recoverable, so
// it does not need a force flag even for dirty worktrees.
func Trash(repoPath, wtPath string) error {
	if err := toTrash(wtPath); err != nil {
		return err
	}
	// The working tree directory is gone; prune drops its metadata.
	_, err := git(repoPath, "worktree", "prune")
	return err
}

// toTrash sends an absolute path to the platform trash.
func toTrash(path string) error {
	switch runtime.GOOS {
	case "darwin":
		if p, _ := exec.LookPath("trash"); p != "" {
			return exec.Command(p, path).Run()
		}
		script := fmt.Sprintf(`tell application "Finder" to delete POSIX file %q`, path)
		return exec.Command("osascript", "-e", script).Run()
	case "linux":
		if p, _ := exec.LookPath("gio"); p != "" {
			return exec.Command(p, "trash", path).Run()
		}
		if p, _ := exec.LookPath("trash-put"); p != "" {
			return exec.Command(p, path).Run()
		}
		return fmt.Errorf("no trash tool found: install glib (gio) or trash-cli")
	default:
		return fmt.Errorf("trash not supported on %s", runtime.GOOS)
	}
}
