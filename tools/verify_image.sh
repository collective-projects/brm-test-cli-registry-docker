#!/bin/bash
set -e
# Script to verify that a local container image matches the remote registry version using digests

IMAGE="$1"  ## eg: 'busybox:stable'

function usage() {
    echo "Usage: $0 <image:tag>"
    echo "Example: $0 busybox:stable"
    exit 1
}

if [ -z "$IMAGE" ]; then
    usage
fi

function error_exit() {
    echo "Error: $1"
    exit 1
}

function command_exists() {
    command -v "$1" >/dev/null 2>&1
}

# Check for required commands
## can docker also be used here, but we standardize on podman for this project?
DOCKER_CMD="podman"

if ! command_exists podman; then
    if command_exists docker; then
        DOCKER_CMD="docker"
    fi
fi

if ! command_exists "$DOCKER_CMD"; then
    error_exit "$DOCKER_CMD is not installed. Please install $DOCKER_CMD to use this script."
fi
if ! command_exists crane; then
    error_exit "crane is not installed. Please install crane (from Google Container Tools) to use this script."
fi

# 1. Get the local architecture (e.g., linux/amd64)
PLATFORM="linux/$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')"

# 3. Get the remote digest FOR THAT SPECIFIC PLATFORM
REMOTE_DIGEST=$(crane digest "$IMAGE" --platform "$PLATFORM")

# 2. Get the local RepoDigest (cleaning the output)
LOCAL_DIGEST=$($DOCKER_CMD image inspect "$IMAGE" --format '{{index .RepoDigests 0}}' | cut -d'@' -f2)

function is_valid_digest() {
    local DIGEST="$1"
    if [[ "$DIGEST" =~ ^sha256:[a-f0-9]{64}$ ]]; then
        return 0
    else
        return 1
    fi
}

## check if the digests are probably valid
if ! is_valid_digest "$REMOTE_DIGEST"; then
    error_exit "Remote digest '$REMOTE_DIGEST' does not appear valid."
fi

if ! is_valid_digest "$LOCAL_DIGEST"; then
    error_exit "Local digest '$LOCAL_DIGEST' does not appear valid."
fi


if [ "$LOCAL_DIGEST" == "$REMOTE_DIGEST" ]; then
    echo "Verified: Image is up-to-date and intact."
    exit 0
else
    echo "Warning: Mismatch found!"
    echo "Local:  $LOCAL_DIGEST"
    echo "Remote: $REMOTE_DIGEST"
    exit -1
fi