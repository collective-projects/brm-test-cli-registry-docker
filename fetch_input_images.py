#!/usr/bin/env python3
import os
import subprocess
import shutil
import hashlib
import sys
import time

# Configuration
OUTPUT_DIR = "data/inputs"
RETRIES = 3

# List of images to creating a mix of shared layers and sizes
IMAGES = [
    "docker.io/library/hello-world:latest",      # Tiny
    "docker.io/library/alpine:3.18",             # Small Base
    "docker.io/library/alpine:3.19",             # Small Base variant
    "docker.io/library/busybox:latest",          # Small
    "docker.io/library/nginx:alpine",            # Mid (Shares alpine)
    "docker.io/library/redis:alpine",            # Mid (Shares alpine)
    "docker.io/library/postgres:alpine",         # Mid-Large (Shares alpine)
    "docker.io/library/python:3.9-slim",         # Mid (Debian based)
    "docker.io/library/debian:bullseye-slim"     # Mid Base
]

def check_tool(name):
    return shutil.which(name) is not None

CRANE_AVAILABLE = check_tool("crane")
PODMAN_AVAILABLE = check_tool("podman")

def calculate_sha256(filepath):
    sha256_hash = hashlib.sha256()
    with open(filepath, "rb") as f:
        # Read and update hash string value in blocks of 4K
        for byte_block in iter(lambda: f.read(4096), b""):
            sha256_hash.update(byte_block)
    return sha256_hash.hexdigest()

def download_image(image_ref, output_path):
    print(f"[{image_ref}] Processing...")
    
    if os.path.exists(output_path):
        # Basic check: is it a non-empty file?
        if os.path.getsize(output_path) > 0:
            print(f"  -> Exists at {output_path}, skipping.")
            return True
        else:
            print("  -> File exists but is empty. Re-downloading.")
            os.remove(output_path)

    for attempt in range(1, RETRIES + 1):
        try:
            # STRATEGY 1: Crane (Preferred)
            if CRANE_AVAILABLE:
                # crane pull <image> <tarball>
                # Use 'pull' instead of 'export' to get full OCI image tar with manifest
                cmd = ["crane", "pull", image_ref, output_path]
                subprocess.run(cmd, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
                return True

            # STRATEGY 2: Podman
            elif PODMAN_AVAILABLE:
                # Podman requires pull then save
                print(f"  -> 'crane' not found, using 'podman' (Attempt {attempt})")
                subprocess.run(["podman", "pull", "-q", image_ref], check=True)
                subprocess.run(["podman", "save", "-o", output_path, image_ref], check=True)
                return True
            
            else:
                print("Error: Neither 'crane' nor 'podman' is installed.")
                sys.exit(1)

        except subprocess.CalledProcessError as e:
            print(f"  -> Attempt {attempt} failed: {e}")
            time.sleep(2)
    
    return False

def main():
    if not os.path.exists(OUTPUT_DIR):
        os.makedirs(OUTPUT_DIR)

    success_count = 0

    print(f"--- Starting Download of {len(IMAGES)} Images ---")
    
    for img in IMAGES:
        # Create a safe filename (replace / and : with _)
        safe_name = img.replace("docker.io/", "").replace("/", "_").replace(":", "_") + ".tar"
        file_path = os.path.join(OUTPUT_DIR, safe_name)
        
        if download_image(img, file_path):
            # Verify file integrity (basic check)
            if os.path.getsize(file_path) < 1024: # Less than 1KB is suspicious for a tar
                print(f"  -> ERROR: File {safe_name} is too small, likely corrupt.")
                if os.path.exists(file_path): os.remove(file_path)
            else:
                # Optional: Calculate hash just to prove we read it okay
                # sha = calculate_sha256(file_path) 
                # print(f"  -> Verified. (SHA: {sha[:12]}...)")
                print(f"  -> OK.")
                success_count += 1
        else:
            print(f"  -> FAILED to download {img}")

    print("-" * 30)
    print(f"Summary: {success_count}/{len(IMAGES)} images ready in '{OUTPUT_DIR}'")
    
    if success_count < len(IMAGES):
        sys.exit(1)

if __name__ == "__main__":
    main()
