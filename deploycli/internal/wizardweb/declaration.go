package wizardweb

import (
	"io/fs"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/lambdawalker/go.infra.composer/reporting"
)

var declarationRepo = regexp.MustCompile(`^github\.com/[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$`)
var commitRevision = regexp.MustCompile(`^[0-9a-f]{40}$`)

func declarationURL(repository, revision string, decl *reporting.Declaration) string {
	if decl == nil || decl.Line < 1 || !declarationRepo.MatchString(repository) || !fs.ValidPath(repository) || !fs.ValidPath(decl.Path) || decl.Path == "." || strings.ContainsAny(decl.Path, "\\:\r\n") {
		return ""
	}
	if !commitRevision.MatchString(revision) {
		revision = "HEAD"
	}
	dest := url.URL{Scheme: "https", Host: "github.com", Path: "/" + strings.TrimPrefix(repository, "github.com/") + "/blob/" + revision + "/" + decl.Path, Fragment: "L" + strconv.Itoa(decl.Line)}
	return dest.String()
}
