package crypto

import (
	"crypto/sha1" //nolint:gosec // change detection, not security; see GenerateSHA
	"fmt"
	"io"

	"github.com/sirupsen/logrus"
)

// GenerateSHA generates SHA from string
func GenerateSHA(data string) string {
	// Not a security use: the hash only detects content changes. A different hash would
	// change every reload annotation and restart every watched workload on upgrade.
	hasher := sha1.New() //nolint:gosec
	_, err := io.WriteString(hasher, data)
	if err != nil {
		logrus.Errorf("Unable to write data in hash writer %v", err)
	}
	sha := hasher.Sum(nil)
	return fmt.Sprintf("%x", sha)
}
