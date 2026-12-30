package agentops

import (
	"strings"

	"github.com/flexdinesh/arto/internal/linkpreview"
	"github.com/flexdinesh/arto/internal/posts"
)

// Links supplies agent-facing URLs for a deployment mode. A policy may
// leave a reading URL empty. Media paths in results and Markdown remain
// site-relative, regardless of SiteURL.
type Links interface {
	PostLinks(post posts.Post) (url, adminURL string)
	SiteURL(path string) string
}

type hostedLinks string

// HostedLinks builds the deployed site's reading, owner and media URLs.
func HostedLinks(baseURL string) Links {
	return hostedLinks(strings.TrimRight(baseURL, "/"))
}

func (l hostedLinks) PostLinks(p posts.Post) (url, adminURL string) {
	adminURL = string(l) + "/p/" + p.ID
	if p.Status == posts.StatusPublished {
		url = string(l) + linkpreview.PostPath(p)
	}
	return url, adminURL
}

func (l hostedLinks) SiteURL(path string) string { return string(l) + path }

type localLinks string

// LocalLinks builds desktop links for the installation, including drafts.
func LocalLinks(scheme string) Links { return localLinks(scheme) }

func (l localLinks) PostLinks(p posts.Post) (url, adminURL string) {
	link := string(l) + "://artifact/" + p.ID
	return link, link
}

func (l localLinks) SiteURL(path string) string { return path }
