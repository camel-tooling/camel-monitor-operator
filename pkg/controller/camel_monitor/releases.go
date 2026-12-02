/*
Licensed to the Apache Software Foundation (ASF) under one or more
contributor license agreements.  See the NOTICE file distributed with
this work for additional information regarding copyright ownership.
The ASF licenses this file to You under the Apache License, Version 2.0
(the "License"); you may not use this file except in compliance with
the License.  You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package monitor

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/camel-tooling/camel-monitor-operator/pkg/platform"
	"github.com/camel-tooling/camel-monitor-operator/pkg/util/log"
)

type MavenMetadata struct {
	GroupID    string          `xml:"groupId"`
	ArtifactID string          `xml:"artifactId"`
	Versioning MavenVersioning `xml:"versioning"`
	FetchedAt  time.Time       `xml:"-"`
}

type MavenVersioning struct {
	Latest  string `xml:"latest"`
	Release string `xml:"release"`
}

// dependency holds only the fields we care about.
type dependency struct {
	GroupID    string `xml:"groupId"`
	ArtifactID string `xml:"artifactId"`
	Version    string `xml:"version"`
}

// bom maps only the path project > dependencyManagement > dependencies > dependency.
// Everything else in the POM (build, plugins, properties, top-level <dependencies>, ...) is skipped.
type bom struct {
	Dependencies []dependency `xml:"dependencyManagement>dependencies>dependency"`
}

type metadataConf struct {
	metadataUrl string
	checkBom    bool
	groupId     string
	artifactId  string
}

// metadataCache keeps the latest metadata fetched from a Maven repository, or the latest failure, for a limited time.
// Every source has its own cache: concurrent reconciles asking for the same source wait for a single fetch and
// share its outcome, whilst the other sources are not affected.
type metadataCache struct {
	mu       sync.Mutex
	metadata *MavenMetadata
	err      error
	failedAt time.Time
}

var (
	camelMainCache       = &metadataCache{}
	camelQuarkusCache    = &metadataCache{}
	camelSpringBootCache = &metadataCache{}

	releaseUpdateHttpClient = &http.Client{
		Timeout: 10 * time.Second,
	}

	defaultCamelMainMavenGA       = "org.apache.camel:camel-core"
	defaultCamelQuarkusMavenGA    = "io.quarkus.platform:quarkus-camel-bom"
	defaultCamelSpringBootMavenGA = "org.apache.camel.springboot:camel-spring-boot-bom"
)

const (
	cacheMetadataTTL = 24 * time.Hour
	// cacheErrorTTL is how long a failure is remembered: the repository is not called again (by any of the
	// monitored applications) until it expires.
	cacheErrorTTL    = 5 * time.Minute
	maxErrorBodySize = 16 * 1024

	camelMainMavenGAEnvVariable       = "CAMEL_MAIN_MAVEN_GA"
	camelQuarkusMavenGAEnvVariable    = "CAMEL_QUARKUS_MAVEN_GA"
	camelSpringBootMavenGAEnvVariable = "CAMEL_SPRING_BOOT_MAVEN_GA"
)

// GetCamelMainMetadata is in charge to recover the Camel Main maven metadata.
func GetCamelMainMetadata(ctx context.Context) (MavenMetadata, error) {
	camelMainMavenMetadataURL, err := metadataURLFromEnv(camelMainMavenGAEnvVariable, defaultCamelMainMavenGA)
	if err != nil {
		return MavenMetadata{}, err
	}

	conf := metadataConf{
		metadataUrl: camelMainMavenMetadataURL,
		checkBom:    false,
	}

	return camelMainCache.get(ctx, conf)
}

// GetCamelQuarkusMetadata is in charge to recover the Camel Quarkus maven metadata. We must make two request:
// 1. to get the quarkus platform version
// 2. to get the camel quarkus core version used in such a platform.
func GetCamelQuarkusMetadata(ctx context.Context) (MavenMetadata, error) {
	camelQuarkusMavenMetadataURL, err := metadataURLFromEnv(camelQuarkusMavenGAEnvVariable, defaultCamelQuarkusMavenGA)
	if err != nil {
		return MavenMetadata{}, err
	}

	conf := metadataConf{
		metadataUrl: camelQuarkusMavenMetadataURL,
		checkBom:    true,
		groupId:     "org.apache.camel.quarkus",
		artifactId:  "camel-quarkus-core",
	}

	return camelQuarkusCache.get(ctx, conf)
}

// GetCamelSpringBootMetadata is in charge to recover the Camel Spring Boot metadata.
func GetCamelSpringBootMetadata(ctx context.Context) (MavenMetadata, error) {
	camelSpringBootMavenMetadataURL, err := metadataURLFromEnv(camelSpringBootMavenGAEnvVariable, defaultCamelSpringBootMavenGA)
	if err != nil {
		return MavenMetadata{}, err
	}

	conf := metadataConf{
		metadataUrl: camelSpringBootMavenMetadataURL,
		checkBom:    false,
	}

	return camelSpringBootCache.get(ctx, conf)
}

func buildMetadataURL(meta string) string {
	return platform.GetMavenBaseRepoUrl() + "/" + meta
}

// metadataURLFromEnv returns the maven-metadata.xml URL of the Maven coordinates set in the given
// environment variable, or of the default coordinates when the variable is not set.
func metadataURLFromEnv(envVariable, defaultCoordinates string) (string, error) {
	coordinates := os.Getenv(envVariable)
	if coordinates == "" {
		coordinates = defaultCoordinates
	}

	path, err := mavenMetadataPath(coordinates)
	if err != nil {
		return "", fmt.Errorf("%s: %w", envVariable, err)
	}

	return buildMetadataURL(path), nil
}

// mavenMetadataPath turns Maven coordinates in the "groupId:artifactId" form into the path of the
// maven-metadata.xml in a Maven repository,
// for instance "org.apache.camel:camel-core" into "org/apache/camel/camel-core/maven-metadata.xml".
func mavenMetadataPath(coordinates string) (string, error) {
	trimmed := strings.TrimSpace(coordinates)
	parts := strings.Split(trimmed, ":")

	if len(parts) != 2 || parts[0] == "" || parts[1] == "" || strings.ContainsAny(trimmed, "/ ") {
		return "", fmt.Errorf("invalid Maven coordinates %q, expected groupId:artifactId", coordinates)
	}

	groupID, artifactID := parts[0], parts[1]

	return mavenGroupPath(groupID) + "/" + artifactID + "/maven-metadata.xml", nil
}

// mavenGroupPath turns a Maven groupId into its path in a Maven repository (eg, "org.apache.camel" into "org/apache/camel").
func mavenGroupPath(groupID string) string {
	return strings.ReplaceAll(groupID, ".", "/")
}

// get recover the metadata as expected in maven-metadata.xml file
// (eg, https://repo1.maven.org/maven2/org/apache/camel/camel-core/maven-metadata.xml). It fetches the url if
// the cache TTL has expired. A failure is cached as well (see cacheErrorTTL), so that an unavailable repository
// is not called by every reconcile.
func (c *metadataCache) get(ctx context.Context, conf metadataConf) (MavenMetadata, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := time.Now()

	if c.metadata != nil && now.Before(c.metadata.FetchedAt.Add(cacheMetadataTTL)) {
		return *c.metadata, nil
	}

	if c.err != nil && now.Before(c.failedAt.Add(cacheErrorTTL)) {
		return MavenMetadata{}, c.err
	}

	metadata, err := fetchMavenMetadata(ctx, conf)
	if err != nil {
		// A canceled request (for instance, the operator is stopping) says nothing about the repository.
		if ctx.Err() == nil {
			c.err = err
			c.failedAt = now
		}

		return MavenMetadata{}, err
	}

	c.metadata = &metadata
	c.err = nil

	return metadata, nil
}

func fetchMavenMetadata(ctx context.Context, conf metadataConf) (MavenMetadata, error) {
	emptyMetadata := MavenMetadata{}

	responseBody, err := fetchResponseBody(ctx, conf.metadataUrl)
	if err != nil {
		return emptyMetadata, err
	}

	defer func() {
		err := responseBody.Close()
		if err != nil {
			log.Error(err, "failed to close response body")
		}
	}()

	// Read from metadata
	metadata, err := readMavenMetadata(responseBody)
	if err != nil {
		return emptyMetadata, fmt.Errorf("decode Maven metadata: %w", err)
	}

	// Read from BOM
	if conf.checkBom {
		bomUrl := buildMetadataURL(buildBomUrl(metadata))

		responseBody, err := fetchResponseBody(ctx, bomUrl)
		if err != nil {
			return emptyMetadata, err
		}

		defer func() {
			err := responseBody.Close()
			if err != nil {
				log.Error(err, "failed to close response body")
			}
		}()

		bom, err := readBom(responseBody)
		if err != nil {
			return emptyMetadata, err
		}

		metadata = adaptBomToMavenMetadata(conf.groupId, conf.artifactId, bom)
		if metadata == nil {
			return emptyMetadata, errors.New("could not fetch properly BOM from " + bomUrl)
		}
	}

	metadata.FetchedAt = time.Now()

	return *metadata, nil
}

func fetchResponseBody(ctx context.Context, url string) (io.ReadCloser, error) {
	// #nosec G704 -- URL comes from trusted administrator configuration.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create Maven metadata request: %w", err)
	}

	// #nosec G704 -- URL comes from trusted administrator configuration.
	resp, err := releaseUpdateHttpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch Maven metadata: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		defer func() {
			err := resp.Body.Close()
			if err != nil {
				log.Error(err, "failed to close response body")
			}
		}()

		body, err := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodySize))
		if err != nil {
			return nil, fmt.Errorf(
				"fetch Maven metadata: unexpected HTTP status %s (failed to read response body: %w)",
				resp.Status,
				err,
			)
		}

		// We log the content of the error but we better not report as it ends up in the
		// failing condition (could be a big chunk of code). This is likely useful info
		// for admin that can access to operator log.
		log.Infof("http call to %s errored with status code %d: %s",
			url, resp.StatusCode, strings.TrimSpace(string(body)))

		return nil, fmt.Errorf(
			"fetch Maven metadata: unexpected HTTP status %s from url %s",
			resp.Status,
			url,
		)
	}

	return resp.Body, nil
}

// Scan the content as a Bom type.
func readBom(r io.Reader) (*bom, error) {
	var p bom

	err := xml.NewDecoder(r).Decode(&p)
	if err != nil {
		return nil, err
	}

	return &p, nil
}

// Scan the content as a Maven metadata type.
func readMavenMetadata(r io.Reader) (*MavenMetadata, error) {
	var metadata MavenMetadata

	err := xml.NewDecoder(r).Decode(&metadata)
	if err != nil {
		return nil, err
	}

	return &metadata, nil
}

// turn a bom into a Maven metadata type.
func adaptBomToMavenMetadata(groupId, artifactId string, b *bom) *MavenMetadata {
	for _, d := range b.Dependencies {
		if d.GroupID == groupId && artifactId == d.ArtifactID {
			return &MavenMetadata{
				GroupID:    d.GroupID,
				ArtifactID: d.ArtifactID,
				Versioning: MavenVersioning{
					Latest:  d.Version,
					Release: d.Version,
				},
			}
		}
	}

	return nil
}

// return the url of the bom referenced in the metadata,
// for instance "io/quarkus/platform/quarkus-camel-bom/3.40.1/quarkus-camel-bom-3.40.1.pom".
func buildBomUrl(meta *MavenMetadata) string {
	gid := mavenGroupPath(meta.GroupID)
	art := meta.ArtifactID + "/" + meta.Versioning.Latest + "/" + meta.ArtifactID + "-" + meta.Versioning.Latest + ".pom"

	return gid + "/" + art
}
