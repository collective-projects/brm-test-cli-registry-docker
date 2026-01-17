package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"golang.org/x/sync/semaphore"
)

// Config holds the configuration for the test run
type Config struct {
	TargetRegistry string
	Files          []string
	GlobalTimeout  time.Duration
	OpTimeout      time.Duration
	Verbose        bool
	Concurrency    int
}

// TestResult holds the outcome of a single image test
type TestResult struct {
	FilePath string
	Ref      string
	Success  bool
	Error    error
	Logs     []string
}

func main() {
	// 1. Parse Arguments
	targetReg := flag.String("target", "localhost:5000", "The target private registry (e.g. localhost:5000)")
	globalTimeout := flag.Duration("timeout-total", 5*time.Minute, "Total application run timeout")
	opTimeout := flag.Duration("timeout-op", 30*time.Second, "Timeout per individual registry operation")
	verbose := flag.Bool("verbose", false, "Enable verbose logging")
	concurrency := flag.Int("concurrency", 1, "Number of concurrent workers")

	flag.Parse()
	files := flag.Args()

	// 2. Validate Input
	if len(files) == 0 {
		fmt.Println("No file arguments provided. Scanning 'data/inputs/*.tar' by default...")
		matches, err := filepath.Glob("data/inputs/*.tar")
		if err != nil {
			log.Fatalf("Error globbing files: %v", err)
		}
		files = matches
		if len(files) == 0 {
			log.Fatal("Error: No files found in data/inputs/ and none provided as args.")
		}
		// Convert paths to file:// format for consistency in processing if needed,
		// but our logic below handles clean paths.
	}

	//maximum concurrency is number of files
	if *concurrency > len(files) {
		*concurrency = len(files)
	}

	// Display Config
	config := Config{
		TargetRegistry: *targetReg,
		Files:          files,
		GlobalTimeout:  *globalTimeout,
		OpTimeout:      *opTimeout,
		Verbose:        *verbose,
		Concurrency:    *concurrency,
	}

	fmt.Println("--- Test Configuration ---")
	fmt.Printf("Target Registry: %s\n", config.TargetRegistry)
	fmt.Printf("Files to test:   %d\n", len(config.Files))
	fmt.Printf("Global Timeout:  %s\n", config.GlobalTimeout)
	fmt.Printf("Op Timeout:      %s\n", config.OpTimeout)
	fmt.Printf("Verbose:         %v\n", config.Verbose)
	fmt.Printf("Concurrency:     %d\n", config.Concurrency)
	fmt.Println("--------------------------")

	// 3. Execution with Global Timeout
	ctx, cancel := context.WithTimeout(context.Background(), config.GlobalTimeout)
	defer cancel()

	var wg sync.WaitGroup
	results := make(chan TestResult, len(config.Files))
	start := time.Now()

	// Semaphore for concurrency control
	sem := semaphore.NewWeighted(int64(config.Concurrency))

	// Launch goroutines with proper concurrency control
	for _, f := range config.Files {
		wg.Add(1)
		go func(filePath string) {
			defer wg.Done()
			// Acquire semaphore slot
			if err := sem.Acquire(ctx, 1); err != nil {
				results <- TestResult{
					FilePath: filePath,
					Success:  false,
					Error:    fmt.Errorf("context canceled: %w", err),
				}
				return
			}
			defer sem.Release(1)

			results <- runSingleTest(ctx, filePath, config)
		}(f)
	}

	// Waiter
	go func() {
		wg.Wait()
		close(results)
	}()

	// 4. Reporting
	var successCount, failCount int
	for res := range results {
		if config.Verbose {
			printVerboseLogs(res)
		} else {
			// Minimal output per file
			status := "PASS"
			if !res.Success {
				status = fmt.Sprintf("FAIL (%v)", res.Error)
			}
			fmt.Printf("[%s] %s\n", status, filepath.Base(res.FilePath))
		}

		if res.Success {
			successCount++
		} else {
			failCount++
		}
	}

	fmt.Println("\n--- Final Results ---")
	fmt.Printf("Duration:   %s\n", time.Since(start))
	fmt.Printf("Successful: %d\n", successCount)
	fmt.Printf("Failed:     %d\n", failCount)

	if failCount > 0 {
		os.Exit(1)
	}
}

func printVerboseLogs(res TestResult) {
	fmt.Printf("\n[Verbose] %s -> %s\n", res.FilePath, res.Ref)
	for _, l := range res.Logs {
		fmt.Println("  " + l)
	}
	if !res.Success {
		fmt.Printf("  -> ERROR: %v\n", res.Error)
	}
}

func runSingleTest(ctx context.Context, rawPath string, cfg Config) TestResult {
	res := TestResult{
		FilePath: rawPath,
		Logs:     []string{},
	}

	logAction := func(format string, args ...interface{}) {
		// Only accumulate logs if verbose is enabled to save memory
		if cfg.Verbose {
			res.Logs = append(res.Logs, fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05.000"), fmt.Sprintf(format, args...)))
		}
	}

	// 1. Clean Path
	// Remove file:// scheme if present
	cleanPath := strings.TrimPrefix(rawPath, "file://")

	// 2. Extract tag from filename
	// Pattern: namespace_image_tag.tar (e.g., library_alpine_3.18.tar)
	baseName := filepath.Base(cleanPath)
	baseName = strings.TrimSuffix(baseName, ".tar")
	parts := strings.Split(baseName, "_")
	if len(parts) < 2 {
		res.Error = fmt.Errorf("invalid filename format, expected pattern: namespace_image_tag.tar")
		return res
	}
	tag := parts[len(parts)-1] // Last segment is the tag
	if tag == "" {
		tag = "latest" // Default to latest if tag is empty
	}
	logAction("Extracted tag: %s", tag)

	// 3. Load Local Image
	// Note: We pass nil for the tag parameter to load the image as-is from the tar
	// The tag extraction above is used later for registry reference naming
	img, err := tarball.ImageFromPath(cleanPath, nil)
	if err != nil {
		res.Error = fmt.Errorf("load tar: %w", err)
		return res
	}

	// Compute Local Digest
	localDigest, err := img.Digest()
	if err != nil {
		res.Error = fmt.Errorf("compute digest: %w", err)
		return res
	}
	logAction("Local Digest: %s", localDigest)

	// 4. Generate Target Reference
	// Use image name from filename + original tag + timestamp for uniqueness
	imageName := strings.Join(parts[:len(parts)-1], "-") // Convert underscores to hyphens for image name
	imageName = strings.ReplaceAll(imageName, ".", "-")  // Replace dots with hyphens

	// Unique tag: original-tag-timestamp
	uniqueTag := fmt.Sprintf("%s-%d", tag, time.Now().UnixNano())
	targetRefStr := fmt.Sprintf("%s/%s:%s", cfg.TargetRegistry, imageName, uniqueTag)

	ref, err := name.ParseReference(targetRefStr)
	if err != nil {
		res.Error = fmt.Errorf("bad ref %s: %w", targetRefStr, err)
		return res
	}
	res.Ref = ref.Name()
	logAction("Target: %s", res.Ref)

	// ---------------------------------------------------------
	// Operations
	// We pass 'remote.WithContext(ctx)' to all calls.
	// No explicit Auth option passed -> defaults to anonymous/no-auth.
	// ---------------------------------------------------------

	// OP 1: Check Existence (Expected: 404)
	logAction("OP: Get Manifest (Pre-check)")
	opCtx, opCancel := context.WithTimeout(ctx, cfg.OpTimeout)
	_, err = remote.Get(ref, remote.WithContext(opCtx))
	opCancel()

	if err == nil {
		logAction("Warn: Image exists, will overwrite.")
	} else if tErr, ok := err.(*transport.Error); ok && tErr.StatusCode == http.StatusNotFound {
		logAction("OK: Image not found (404) as expected.")
	} else {
		// It might be a connection error, but we proceed to try Pushing anyway?
		// Or fail strictly? Let's log and proceed.
		logAction("Info: Pre-check error: %v", err)
	}

	// OP 2: Push
	logAction("OP: Push")
	opCtx, opCancel = context.WithTimeout(ctx, cfg.OpTimeout)
	err = remote.Write(ref, img, remote.WithContext(opCtx))
	opCancel()
	if err != nil {
		res.Error = fmt.Errorf("push to %s: %w", res.Ref, err)
		return res
	}
	logAction("OK: Push successful")

	// OP 3: Check Existence (Expected: Found)
	logAction("OP: Get Manifest (Post-push)")
	opCtx, opCancel = context.WithTimeout(ctx, cfg.OpTimeout)
	remoteDesc, err := remote.Get(ref, remote.WithContext(opCtx))
	opCancel()
	if err != nil {
		res.Error = fmt.Errorf("post-push verification failed for %s: %w", res.Ref, err)
		return res
	}
	logAction("Remote Digest: %s", remoteDesc.Digest)
	logAction("OK: Image found in registry after push")

	// OP 4: Pull & Verify
	logAction("OP: Pull & Verify")
	opCtx, opCancel = context.WithTimeout(ctx, cfg.OpTimeout)
	pulledImg, err := remote.Image(ref, remote.WithContext(opCtx))
	opCancel()
	if err != nil {
		res.Error = fmt.Errorf("pull image %s: %w", res.Ref, err)
		return res
	}
	logAction("OK: Pull successful")

	pulledDigest, err := pulledImg.Digest()
	if err != nil {
		res.Error = fmt.Errorf("compute pulled image digest: %w", err)
		return res
	}

	if pulledDigest != localDigest {
		res.Error = fmt.Errorf("digest mismatch for %s: local=%s remote=%s", res.Ref, localDigest, pulledDigest)
		return res
	}
	logAction("OK: Digest verified (local matches remote)")

	// OP 5: Delete
	logAction("OP: Delete")
	opCtx, opCancel = context.WithTimeout(ctx, cfg.OpTimeout)
	err = remote.Delete(ref, remote.WithContext(opCtx))
	opCancel()
	if err != nil {
		// Note: Delete often fails on private registries if not explicitly enabled in config
		// We log this as a warning but don't fail the test since push/pull/verify succeeded
		logAction("WARN: Delete failed (may require registry storage.delete.enabled=true): %v", err)
	} else {
		logAction("OK: Delete successful")

		// OP 6: Verify Deletion (only if delete succeeded)
		logAction("OP: Check Deletion")
		opCtx, opCancel = context.WithTimeout(ctx, cfg.OpTimeout)
		_, err = remote.Get(ref, remote.WithContext(opCtx))
		opCancel()
		if err == nil {
			res.Error = fmt.Errorf("image %s still accessible after deletion", res.Ref)
			return res
		}
		// Expected error (404) confirms deletion
		if tErr, ok := err.(*transport.Error); ok && tErr.StatusCode == http.StatusNotFound {
			logAction("OK: Deletion verified (404)")
		} else {
			logAction("OK: Image not accessible (deletion assumed successful)")
		}
	}

	res.Success = true
	return res
}
