package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/neuron-runtime/neuron/application/capabilityruntime"
	"github.com/neuron-runtime/neuron/application/internal/githubrepo"
	capabilityrt "github.com/neuron-runtime/neuron/shared/types/capabilityruntime"
)

// manifestAssetName is the preferred runtime.json location inside a release.
const manifestAssetName = "runtime.json"

// packageArchiveAsset finds the capability runtime package archive asset in a release.
// The exact <type>-<version>-capabilityruntime.neuron.tar.gz name wins; otherwise any
// asset carrying the canonical package archive suffix is accepted, trusting
// the manifest inside the archive to reconcile identity at install time.
func packageArchiveAsset(release *githubrepo.Release, typ, version string) (githubrepo.Asset, bool) {
	if asset, ok := release.AssetByName(capabilityrt.PackageArchiveName(typ, version)); ok {
		return asset, true
	}
	for _, a := range release.Assets {
		if strings.HasSuffix(a.Name, capabilityrt.PackageArchiveSuffix) {
			return a, true
		}
	}
	return githubrepo.Asset{}, false
}

// buildPackage assembles an capabilityruntime.Package for one release. The capability runtime
// package archive (<type>-<version>-capabilityruntime.neuron.tar.gz) is the preferred
// distribution: one immutable asset containing runtime.json plus every
// platform artifact. Its inner manifest is authoritative, so no separate
// manifest fetch happens here and identity/version are reconciled at install
// time. When no package archive exists, the manifest is read from the release
// (asset, then raw repository file) and the platform artifact for the
// capability runtime's runtime kind is bound.
func (r *Registry) buildPackage(
	ctx context.Context,
	typ, version string,
	ref RepoRef,
	release *githubrepo.Release,
) (*capabilityruntime.Package, error) {

	// Package archive distribution.
	if asset, ok := packageArchiveAsset(release, typ, version); ok {
		pkg := &capabilityruntime.Package{
			Type:     typ,
			Version:  version,
			Registry: r.Name(),
			Artifact: capabilityruntime.Artifact{
				URL:  asset.BrowserDownloadURL,
				Name: asset.Name,
			},
		}

		// Read SHA256SUMS from the release assets and set the artifact checksum.
		// The GitHub release workflow uploads a SHA256SUMS asset alongside the
		// archive; reading it here ensures the installed artifact's integrity is
		// verified before installation. Local authoring artifacts may omit checksums.
		if sumsAsset, ok := release.AssetByName("SHA256SUMS"); ok {
			sumsData, err := r.client.Get(ctx, sumsAsset.BrowserDownloadURL)
			if err == nil {
				sumsStr := string(sumsData)
				// Parse the standard sha256sum format: <hex>  <filename>
				// Find the line matching this archive's name.
				for _, line := range strings.Split(sumsStr, "\n") {
					line = strings.TrimSpace(line)
					if line == "" {
						continue
					}
					parts := strings.SplitN(line, "  ", 2)
					if len(parts) == 2 {
						hexPart := strings.TrimSpace(parts[0])
						filePart := strings.TrimSpace(parts[1])
						if filePart == asset.Name {
							if len(hexPart) == sha256.Size*2 {
								if decoded, hexErr := hex.DecodeString(hexPart); hexErr == nil && len(decoded) == sha256.Size {
									pkg.Artifact.SHA256 = hexPart
								}
							}
						}
					}
				}
			}
		}

		return pkg, nil
	}

	// Legacy per-platform distribution.
	manifestBytes, source, err := r.fetchManifest(ctx, ref, release)
	if err != nil {
		return nil, err
	}
	if len(manifestBytes) == 0 {
		return nil, fmt.Errorf(
			"capability runtime %s@%s: runtime.json not found in release %s or repository",
			typ, version, ref.Owner+"/"+ref.Repo,
		)
	}

	m, err := capabilityruntime.ParseManifest(manifestBytes)
	if err != nil {
		return nil, err
	}

	// The release must actually serve this capability runtime's version.
	if v := strings.TrimPrefix(m.Metadata.Version, "v"); v != "" && v != version {
		return nil, fmt.Errorf(
			"capability runtime %s: manifest version %s does not match release version %s (release %s)",
			typ, m.Metadata.Version, version, source,
		)
	}

	pkg := capabilityruntime.PackageFromManifest(m, r.Name(), version)
	pkg.Manifest = manifestBytes

	// Bind the platform artifact for the capability runtime's runtime kind. WASM modules
	// select the "wasm32-wasi" key; process capability runtimes select the host key.
	platformKey := capabilityruntime.PlatformForRuntime(m.Runtime.Type)
	if platform, ok := m.Platforms[platformKey]; ok && platform.Artifact != "" {
		if asset, found := release.AssetByName(platform.Artifact); found {
			pkg.Artifact = capabilityruntime.Artifact{
				URL:    asset.BrowserDownloadURL,
				Name:   asset.Name,
				SHA256: platform.SHA256,
			}
		} else {
			// Fall back to raw URL construction; the manifest is authoritative
			// for the artifact name even when the asset listing lags.
			pkg.Artifact = capabilityruntime.Artifact{
				URL:    githubrepo.RawDownloadURL(ref.Owner, ref.Repo, release.TagName, platform.Artifact),
				Name:   platform.Artifact,
				SHA256: platform.SHA256,
			}
		}
	}

	return pkg, nil
}

// fetchManifest returns the validated runtime.json bytes. Precedence: release
// asset named runtime.json, then the raw repository file at the release tag.
func (r *Registry) fetchManifest(ctx context.Context, ref RepoRef, release *githubrepo.Release) ([]byte, string, error) {
	if asset, ok := release.AssetByName(manifestAssetName); ok {
		data, err := r.client.Get(ctx, asset.BrowserDownloadURL)
		if err != nil {
			return nil, "", err
		}
		return data, "asset " + asset.Name, nil
	}

	raw := githubrepo.RawFileURL(ref.Owner, ref.Repo, release.TagName, manifestAssetName)
	data, err := r.client.Get(ctx, raw)
	if err != nil {
		if githubrepo.IsNotFound(err) {
			return nil, "", nil
		}
		return nil, "", err
	}
	return data, "raw " + raw, nil
}
