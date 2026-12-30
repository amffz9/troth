// Package update asks the releases page whether a newer Troth exists. It is
// the only part of the program that contacts anything but the user's own
// databases, and it sends nothing about them: one request for the public list
// of releases, with the running version in the User-Agent.
package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// ReleasesPage is where a person downloads a release.
	ReleasesPage = "https://github.com/amffz9/troth/releases"
	// releasesList answers with the newest releases as JSON. The address of
	// the newest one alone leaves out pre-releases, which every release so
	// far is.
	releasesList = "https://api.github.com/repos/amffz9/troth/releases?per_page=20"

	longestWait  = 10 * time.Second
	longestReply = 8 << 20 // bytes; the list holds the notes of every release, and is far smaller
)

// Status is what one check found.
type Status struct {
	Current string `json:"current"`
	Latest  string `json:"latest"` // the newest release, without the "v"
	Newer   bool   `json:"newer"`  // Latest is newer than Current
	Page    string `json:"page"`   // where to download it
}

// Checker checks for the running version. The zero Source and Client are the
// real releases list and a client of its own.
type Checker struct {
	Current string
	Source  string
	Client  *http.Client
}

// release is the part of one entry of the list that is read.
type release struct {
	Tag   string `json:"tag_name"`
	Draft bool   `json:"draft"`
}

// CheckForUpdate reads the list of releases and names the newest.
func (c Checker) CheckForUpdate(ctx context.Context) (Status, error) {
	releases, err := c.releases(ctx)
	if err != nil {
		return Status{}, fmt.Errorf("Troth could not ask for the newest release: %w", err)
	}
	status := Status{Current: c.Current, Latest: c.Current, Page: ReleasesPage}
	newest, _ := parse(c.Current)
	for _, r := range releases {
		found, ok := parse(r.Tag)
		if r.Draft || !ok || !found.newerThan(newest) {
			continue
		}
		newest = found
		status.Latest = strings.TrimPrefix(r.Tag, "v")
		status.Newer = true
	}
	return status, nil
}

func (c Checker) releases(ctx context.Context) ([]release, error) {
	source, client := c.Source, c.Client
	if source == "" {
		source = releasesList
	}
	if client == nil {
		client = &http.Client{}
	}
	ctx, cancel := context.WithTimeout(ctx, longestWait)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "Troth/"+c.Current)
	reply, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the releases page answered %s", reply.Status)
	}
	var releases []release
	if err := json.NewDecoder(io.LimitReader(reply.Body, longestReply)).Decode(&releases); err != nil {
		return nil, fmt.Errorf("the answer of the releases page could not be read: %w", err)
	}
	return releases, nil
}

// IsNewer reports whether one version, such as "0.7.0", comes after another.
// What is no version is not newer, and nothing is newer than it.
func IsNewer(one, than string) bool {
	first, ok := parse(one)
	second, okToo := parse(than)
	return ok && okToo && first.newerThan(second)
}

// version is major, minor and patch.
type version [3]int

// parse reads "0.4.0" or "v0.4.0". What follows a hyphen or a plus sign, as
// in "0.5.0-beta", is left out: such a release counts as 0.5.0.
func parse(text string) (version, bool) {
	text = strings.TrimPrefix(strings.TrimSpace(text), "v")
	if cut := strings.IndexAny(text, "-+"); cut >= 0 {
		text = text[:cut]
	}
	parts := strings.Split(text, ".")
	if len(parts) != len(version{}) {
		return version{}, false
	}
	var parsed version
	for i, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil || number < 0 {
			return version{}, false
		}
		parsed[i] = number
	}
	return parsed, true
}

func (v version) newerThan(other version) bool {
	for i := range v {
		if v[i] != other[i] {
			return v[i] > other[i]
		}
	}
	return false
}
