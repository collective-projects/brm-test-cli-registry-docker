module github.com/collective-projects/brm-test-cli-registry-docker

go 1.25.5

// We should not need this line, snce we are using a workspace and the brm-config module is in the workspace
replace github.com/collective-projects/brm-config => ../brm-config

require (
	github.com/google/go-containerregistry v0.20.7
	golang.org/x/sync v0.19.0
)

require (
	github.com/containerd/stargz-snapshotter/estargz v0.18.1 // indirect
	github.com/docker/cli v29.0.3+incompatible // indirect
	github.com/docker/distribution v2.8.3+incompatible // indirect
	github.com/docker/docker-credential-helpers v0.9.3 // indirect
	github.com/klauspost/compress v1.18.1 // indirect
	github.com/mitchellh/go-homedir v1.1.0 // indirect
	github.com/opencontainers/go-digest v1.0.0 // indirect
	github.com/opencontainers/image-spec v1.1.1 // indirect
	github.com/sirupsen/logrus v1.9.3 // indirect
	github.com/vbatts/tar-split v0.12.2 // indirect
	golang.org/x/sys v0.38.0 // indirect
)
