package github

import "net/url"

// NewIssueURL fills the issue form without making a request or opening it.
func NewIssueURL(owner, repository, title, body string) string {
	return "https://github.com/" + url.PathEscape(owner) + "/" + url.PathEscape(repository) + "/issues/new?" + url.Values{"title": {title}, "body": {body}}.Encode()
}
