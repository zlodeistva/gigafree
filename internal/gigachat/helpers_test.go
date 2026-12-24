package gigachat

import "os"

// writeFile is a tiny helper so tests do not import os/path just for one write.
func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
