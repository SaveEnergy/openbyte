// Command ghcr-cleanup prunes old commit-SHA GHCR container versions and their
// unreferenced child manifests while preserving release tags, channel tags,
// recent SHA rollbacks, and all child manifests referenced by any kept index.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const (
	defaultAPIURL      = "https://api.github.com"
	defaultRegistryURL = "https://ghcr.io"
	githubAPIVersion   = "2022-11-28"
	manifestAccept     = "application/vnd.oci.image.index.v1+json, " +
		"application/vnd.docker.distribution.manifest.list.v2+json, " +
		"application/vnd.oci.image.manifest.v1+json, " +
		"application/vnd.docker.distribution.manifest.v2+json"
	maxResponseBytes = 16 << 20
)

type config struct {
	owner       string
	pkg         string
	token       string
	apiURL      string
	registryURL string
	keepSHA     int
	minAge      time.Duration
	dryRun      bool
	now         func() time.Time
	httpClient  *http.Client
	out         io.Writer
}

type packageVersion struct {
	ID        int64            `json:"id"`
	Name      string           `json:"name"`
	CreatedAt time.Time        `json:"created_at"`
	UpdatedAt time.Time        `json:"updated_at"`
	Metadata  *versionMetadata `json:"metadata"`
}

type versionMetadata struct {
	PackageType string             `json:"package_type"`
	Container   *containerMetadata `json:"container"`
}

type containerMetadata struct {
	Tags []string `json:"tags"`
}

type manifestDoc struct {
	MediaType string               `json:"mediaType"`
	Manifests []manifestDescriptor `json:"manifests"`
}

type manifestDescriptor struct {
	Digest string `json:"digest"`
}

type ghcrClient struct {
	cfg           config
	apiBase       *url.URL
	registryBase  *url.URL
	registryToken string
}

type cleanupPlan struct {
	protectedTagged []packageVersion
	keptSHA         []packageVersion
	keptReferenced  []packageVersion
	keptYoung       []packageVersion
	deleteTagged    []packageVersion
	deleteUntagged  []packageVersion
}

func main() {
	var cfg config
	flag.StringVar(&cfg.owner, "owner", "", "GitHub owner (user or organization)")
	flag.StringVar(&cfg.pkg, "package", "", "GHCR container package name")
	flag.StringVar(&cfg.apiURL, "api-url", defaultAPIURL, "GitHub REST API base URL")
	flag.StringVar(&cfg.registryURL, "registry-url", defaultRegistryURL, "GHCR registry base URL")
	flag.IntVar(&cfg.keepSHA, "keep-sha", 20, "Number of newest commit-SHA-only versions to keep")
	flag.DurationVar(&cfg.minAge, "min-age", 24*time.Hour, "Minimum age before any version can be deleted")
	flag.BoolVar(&cfg.dryRun, "dry-run", false, "Log planned deletions without deleting versions")
	flag.Parse()

	cfg.token = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	cfg.out = os.Stdout

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	if err := run(ctx, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "ghcr-cleanup: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config) error {
	if err := validateConfig(&cfg); err != nil {
		return err
	}
	client, err := newGHCRClient(cfg)
	if err != nil {
		return err
	}

	ownerPrefix, err := client.ownerPathPrefix(ctx)
	if err != nil {
		return fmt.Errorf("resolve owner type: %w", err)
	}

	versions, err := client.listActiveVersions(ctx, ownerPrefix)
	if err != nil {
		return fmt.Errorf("list package versions: %w", err)
	}

	plan, err := buildPlan(ctx, client, versions, cfg.keepSHA, cfg.minAge, cfg.now())
	if err != nil {
		return err
	}

	fmt.Fprintf(cfg.out, "ghcr-cleanup: active=%d protected_tagged=%d kept_sha=%d kept_referenced=%d kept_young=%d delete_tagged=%d delete_untagged=%d dry_run=%t\n",
		len(versions),
		len(plan.protectedTagged),
		len(plan.keptSHA),
		len(plan.keptReferenced),
		len(plan.keptYoung),
		len(plan.deleteTagged),
		len(plan.deleteUntagged),
		cfg.dryRun,
	)

	for _, v := range plan.protectedTagged {
		fmt.Fprintf(cfg.out, "keep protected id=%d digest=%s tags=%s\n", v.ID, v.Name, strings.Join(versionTags(v), ","))
	}

	// Delete unkept tagged parents before unreferenced untagged children so an
	// interrupted run never leaves a tagged index pointing at deleted children.
	toDelete := make([]packageVersion, 0, len(plan.deleteTagged)+len(plan.deleteUntagged))
	toDelete = append(toDelete, plan.deleteTagged...)
	toDelete = append(toDelete, plan.deleteUntagged...)

	for _, v := range toDelete {
		tags := versionTags(v)
		kind := "untagged"
		if len(tags) > 0 {
			kind = "sha:" + strings.Join(tags, ",")
		}
		if cfg.dryRun {
			fmt.Fprintf(cfg.out, "dry-run delete id=%d digest=%s kind=%s updated=%s\n",
				v.ID, v.Name, kind, versionTime(v).UTC().Format(time.RFC3339))
			continue
		}
		if err := client.deleteVersion(ctx, ownerPrefix, v.ID); err != nil {
			return fmt.Errorf("delete version id=%d (%s): %w", v.ID, v.Name, err)
		}
		fmt.Fprintf(cfg.out, "deleted id=%d digest=%s kind=%s updated=%s\n",
			v.ID, v.Name, kind, versionTime(v).UTC().Format(time.RFC3339))
	}
	return nil
}

func validateConfig(cfg *config) error {
	if strings.TrimSpace(cfg.owner) == "" {
		return errors.New("missing --owner")
	}
	if strings.TrimSpace(cfg.pkg) == "" {
		return errors.New("missing --package")
	}
	if cfg.token == "" {
		return errors.New("GITHUB_TOKEN is required")
	}
	if cfg.keepSHA < 1 {
		return errors.New("--keep-sha must be >= 1")
	}
	if cfg.minAge < 0 {
		return errors.New("--min-age must be >= 0")
	}
	if cfg.apiURL == "" {
		cfg.apiURL = defaultAPIURL
	}
	if cfg.registryURL == "" {
		cfg.registryURL = defaultRegistryURL
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.httpClient == nil {
		cfg.httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	if cfg.out == nil {
		cfg.out = io.Discard
	}
	return nil
}

func newGHCRClient(cfg config) (*ghcrClient, error) {
	apiBase, err := url.Parse(strings.TrimRight(cfg.apiURL, "/"))
	if err != nil || apiBase.Scheme == "" || apiBase.Host == "" {
		return nil, fmt.Errorf("invalid --api-url %q", cfg.apiURL)
	}
	registryBase, err := url.Parse(strings.TrimRight(cfg.registryURL, "/"))
	if err != nil || registryBase.Scheme == "" || registryBase.Host == "" {
		return nil, fmt.Errorf("invalid --registry-url %q", cfg.registryURL)
	}
	return &ghcrClient{
		cfg:          cfg,
		apiBase:      apiBase,
		registryBase: registryBase,
	}, nil
}

func buildPlan(
	ctx context.Context,
	client *ghcrClient,
	versions []packageVersion,
	keepSHA int,
	minAge time.Duration,
	now time.Time,
) (cleanupPlan, error) {
	var plan cleanupPlan
	var shaOnly []packageVersion
	var untagged []packageVersion

	for _, v := range versions {
		if !isContainerVersion(v) {
			return cleanupPlan{}, fmt.Errorf("version id=%d (%s) missing container metadata", v.ID, v.Name)
		}
		tags := versionTags(v)
		switch {
		case len(tags) == 0:
			untagged = append(untagged, v)
		case allCommitSHATags(tags):
			shaOnly = append(shaOnly, v)
		default:
			plan.protectedTagged = append(plan.protectedTagged, v)
		}
	}

	sortNewestFirst(shaOnly)
	for i, v := range shaOnly {
		if i < keepSHA || isYoung(v, minAge, now) {
			plan.keptSHA = append(plan.keptSHA, v)
		} else {
			plan.deleteTagged = append(plan.deleteTagged, v)
		}
	}

	keptParents := make([]packageVersion, 0, len(plan.protectedTagged)+len(plan.keptSHA))
	keptParents = append(keptParents, plan.protectedTagged...)
	keptParents = append(keptParents, plan.keptSHA...)

	referenced, err := collectReferencedDigests(ctx, client, keptParents)
	if err != nil {
		return cleanupPlan{}, fmt.Errorf("resolve kept image manifests (aborting before any deletion): %w", err)
	}

	sortNewestFirst(untagged)
	for _, v := range untagged {
		switch {
		case referenced[v.Name]:
			plan.keptReferenced = append(plan.keptReferenced, v)
		case isYoung(v, minAge, now):
			plan.keptYoung = append(plan.keptYoung, v)
		default:
			plan.deleteUntagged = append(plan.deleteUntagged, v)
		}
	}

	return plan, nil
}

func collectReferencedDigests(ctx context.Context, client *ghcrClient, kept []packageVersion) (map[string]bool, error) {
	referenced := make(map[string]bool)
	visited := make(map[string]bool)
	queue := make([]string, 0, len(kept))

	for _, v := range kept {
		if v.Name == "" {
			return nil, fmt.Errorf("kept version id=%d has empty digest", v.ID)
		}
		if !visited[v.Name] {
			visited[v.Name] = true
			queue = append(queue, v.Name)
		}
	}

	for len(queue) > 0 {
		digest := queue[0]
		queue = queue[1:]

		doc, err := client.fetchManifest(ctx, digest)
		if err != nil {
			return nil, fmt.Errorf("manifest %s: %w", digest, err)
		}
		for _, child := range doc.Manifests {
			if child.Digest == "" {
				return nil, fmt.Errorf("manifest %s contains child descriptor with empty digest", digest)
			}
			referenced[child.Digest] = true
			if !visited[child.Digest] {
				visited[child.Digest] = true
				queue = append(queue, child.Digest)
			}
		}
	}

	return referenced, nil
}

func isContainerVersion(v packageVersion) bool {
	return v.Metadata != nil &&
		v.Metadata.PackageType == "container" &&
		v.Metadata.Container != nil
}

func versionTags(v packageVersion) []string {
	if !isContainerVersion(v) {
		return nil
	}
	return v.Metadata.Container.Tags
}

func allCommitSHATags(tags []string) bool {
	if len(tags) == 0 {
		return false
	}
	for _, tag := range tags {
		if !isCommitSHATag(tag) {
			return false
		}
	}
	return true
}

func isCommitSHATag(tag string) bool {
	if len(tag) != 40 {
		return false
	}
	for i := range len(tag) {
		c := tag[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func versionTime(v packageVersion) time.Time {
	if !v.UpdatedAt.IsZero() {
		return v.UpdatedAt
	}
	return v.CreatedAt
}

func isYoung(v packageVersion, minAge time.Duration, now time.Time) bool {
	if minAge <= 0 {
		return false
	}
	ts := versionTime(v)
	if ts.IsZero() {
		return true
	}
	return now.Sub(ts) < minAge
}

func sortNewestFirst(versions []packageVersion) {
	slices.SortFunc(versions, func(a, b packageVersion) int {
		ta, tb := versionTime(a), versionTime(b)
		if ta.After(tb) {
			return -1
		}
		if ta.Before(tb) {
			return 1
		}
		if a.ID > b.ID {
			return -1
		}
		if a.ID < b.ID {
			return 1
		}
		return 0
	})
}

func (c *ghcrClient) ownerPathPrefix(ctx context.Context) (string, error) {
	endpoint := fmt.Sprintf("%s/users/%s", c.apiBase.String(), url.PathEscape(c.cfg.owner))
	var account struct {
		Type string `json:"type"`
	}
	if err := c.doGitHubJSON(ctx, http.MethodGet, endpoint, &account); err != nil {
		return "", err
	}
	if strings.EqualFold(account.Type, "Organization") {
		return "orgs", nil
	}
	return "users", nil
}

func (c *ghcrClient) listActiveVersions(ctx context.Context, ownerPrefix string) ([]packageVersion, error) {
	nextURL := fmt.Sprintf("%s/%s/%s/packages/container/%s/versions?per_page=100&state=active",
		c.apiBase.String(),
		ownerPrefix,
		url.PathEscape(c.cfg.owner),
		url.PathEscape(c.cfg.pkg),
	)

	var all []packageVersion
	for nextURL != "" {
		req, err := c.newGitHubRequest(ctx, http.MethodGet, nextURL)
		if err != nil {
			return nil, err
		}
		resp, err := c.cfg.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := readLimited(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GET %s: HTTP %d: %s", nextURL, resp.StatusCode, strings.TrimSpace(string(body)))
		}
		var page []packageVersion
		if err := json.Unmarshal(body, &page); err != nil {
			return nil, fmt.Errorf("decode versions page: %w", err)
		}
		all = append(all, page...)

		next, err := parseNextLink(resp.Header.Get("Link"), c.apiBase)
		if err != nil {
			return nil, err
		}
		nextURL = next
	}
	return all, nil
}

func (c *ghcrClient) deleteVersion(ctx context.Context, ownerPrefix string, id int64) error {
	endpoint := fmt.Sprintf("%s/%s/%s/packages/container/%s/versions/%d",
		c.apiBase.String(),
		ownerPrefix,
		url.PathEscape(c.cfg.owner),
		url.PathEscape(c.cfg.pkg),
		id,
	)
	req, err := c.newGitHubRequest(ctx, http.MethodDelete, endpoint)
	if err != nil {
		return err
	}
	resp, err := c.cfg.httpClient.Do(req)
	if err != nil {
		return err
	}
	body, readErr := readLimited(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("DELETE %s: HTTP %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

func (c *ghcrClient) fetchManifest(ctx context.Context, digest string) (manifestDoc, error) {
	if c.registryToken == "" {
		if err := c.refreshRegistryToken(ctx); err != nil {
			return manifestDoc{}, err
		}
	}

	endpoint := fmt.Sprintf("%s/v2/%s/%s/manifests/%s",
		c.registryBase.String(),
		url.PathEscape(strings.ToLower(c.cfg.owner)),
		url.PathEscape(strings.ToLower(c.cfg.pkg)),
		url.PathEscape(digest),
	)

	for attempt := range 2 {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return manifestDoc{}, err
		}
		req.Header.Set("Authorization", "Bearer "+c.registryToken)
		req.Header.Set("Accept", manifestAccept)

		resp, err := c.cfg.httpClient.Do(req)
		if err != nil {
			return manifestDoc{}, err
		}
		body, readErr := readLimited(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			return manifestDoc{}, readErr
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			if err := c.refreshRegistryToken(ctx); err != nil {
				return manifestDoc{}, err
			}
			continue
		}
		if resp.StatusCode != http.StatusOK {
			return manifestDoc{}, fmt.Errorf("GET %s: HTTP %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
		}
		var doc manifestDoc
		if err := json.Unmarshal(body, &doc); err != nil {
			return manifestDoc{}, fmt.Errorf("decode manifest: %w", err)
		}
		return doc, nil
	}
	return manifestDoc{}, errors.New("registry authentication failed after retry")
}

func (c *ghcrClient) refreshRegistryToken(ctx context.Context) error {
	repo := strings.ToLower(c.cfg.owner) + "/" + strings.ToLower(c.cfg.pkg)
	endpoint := fmt.Sprintf("%s/token?service=ghcr.io&scope=%s",
		c.registryBase.String(),
		url.QueryEscape("repository:"+repo+":pull"),
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.cfg.owner, c.cfg.token)

	resp, err := c.cfg.httpClient.Do(req)
	if err != nil {
		return err
	}
	body, readErr := readLimited(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d: %s", endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var tokenResp struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return fmt.Errorf("decode registry token: %w", err)
	}
	if tokenResp.Token == "" {
		return errors.New("empty registry bearer token")
	}
	c.registryToken = tokenResp.Token
	return nil
}

func (c *ghcrClient) newGitHubRequest(ctx context.Context, method, endpoint string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", githubAPIVersion)
	return req, nil
}

func (c *ghcrClient) doGitHubJSON(ctx context.Context, method, endpoint string, dst any) error {
	req, err := c.newGitHubRequest(ctx, method, endpoint)
	if err != nil {
		return err
	}
	resp, err := c.cfg.httpClient.Do(req)
	if err != nil {
		return err
	}
	body, readErr := readLimited(resp.Body)
	resp.Body.Close()
	if readErr != nil {
		return readErr
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: HTTP %d: %s", method, endpoint, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, dst)
}

func parseNextLink(header string, apiBase *url.URL) (string, error) {
	if header == "" {
		return "", nil
	}
	for part := range strings.SplitSeq(header, ",") {
		part = strings.TrimSpace(part)
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		start := strings.IndexByte(part, '<')
		end := strings.IndexByte(part, '>')
		if start < 0 || end <= start+1 {
			return "", fmt.Errorf("malformed Link header: %q", header)
		}
		raw := part[start+1 : end]
		parsed, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("invalid next Link URL %q: %w", raw, err)
		}
		if !parsed.IsAbs() {
			parsed = apiBase.ResolveReference(parsed)
		}
		if !strings.EqualFold(parsed.Scheme, apiBase.Scheme) || !strings.EqualFold(parsed.Host, apiBase.Host) {
			return "", fmt.Errorf("refusing cross-origin next Link URL %q", raw)
		}
		return parsed.String(), nil
	}
	return "", nil
}

func readLimited(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxResponseBytes {
		return nil, fmt.Errorf("response body exceeds %d bytes", maxResponseBytes)
	}
	return data, nil
}
