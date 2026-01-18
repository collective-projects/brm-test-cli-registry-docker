#!/bin/bash
set -e # Exit immediately if a command exits with a non-zero status

# Configuration
REGISTRY_NAME="test-registry-local"
REGISTRY_PORT="5000"
TEST_DIR="data/inputs"

# Cleanup function to ensure the registry stops even if tests fail
cleanup() {
    echo ""
    echo "--- Teardown ---"
    echo "Deleting built Go binary..."
    rm -f docker-tester

    if podman ps -a --format "{{.Names}}" | grep -q "$REGISTRY_NAME"; then
        echo "Stopping local registry container..."
        podman rm -f "$REGISTRY_NAME" > /dev/null
    fi
}
trap cleanup EXIT

echo "========================================"
echo "      Docker Registry Load Tester       "
echo "========================================"

# 1. Prepare Data
echo "[1/4] checking test data..."
if [ ! -d "$TEST_DIR" ] || [ -z "$(ls -A $TEST_DIR)" ]; then
    echo "Data directory empty or missing. Running setup script..."
    python3 fetch_input_images.py
else
    echo "Test data found in $TEST_DIR. Skipping download."
fi

# 2. Start Local Registry
echo "[2/4] Starting local registry (registry:2)..."
if podman ps --format "{{.Names}}" | grep -q "$REGISTRY_NAME"; then
    echo "Registry already running."
else
    # We use -d for detached, -p to bind port
    ## NOTE: Image deletion still does not work; requires running the garbage collector after deletions? ...
    podman run -d -p ${REGISTRY_PORT}:5000 --name "$REGISTRY_NAME" -e REGISTRY_STORAGE_DELETE_ENABLED=true registry:2 > /dev/null
    
    # Give it a moment to wake up
    echo "Waiting for registry to be ready..."
    for i in {1..10}; do
        if curl -s http://localhost:${REGISTRY_PORT}/v2/ > /dev/null; then
            break
        fi
        sleep 1
    done
fi

# 3. Build Go Client
echo "[3/4] Building Go Test Client..."
go mod tidy
go build -o docker-tester main.go

# 4. Run Tests
echo "[4/4] Running Tests..."
echo "Target: localhost:${REGISTRY_PORT}"

# Pass all script arguments to the Go program
# If no arguments provided, use default settings
if [ $# -eq 0 ]; then
    echo "No arguments provided. Using defaults: -target localhost:${REGISTRY_PORT}/load-test -timeout-total 2m -verbose"
    ./docker-tester \
        -target "localhost:${REGISTRY_PORT}/load-test" \
        -timeout-total 2m \
        -verbose
else
    echo "Running with custom arguments: $@"
    ./docker-tester "$@"
fi

echo ""
echo "Test Run Complete."
