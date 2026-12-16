package cover

import "context"

// FakeImageGenerator is the in-memory ImageGenerator stand-in, mirroring the
// driver package's FakeDriver (ai/driver, S1404). Tests bind it instead of the
// production image client so no real outbound call is ever made, and it records
// every prompt it receives for shape assertions. A zero FakeImageGenerator
// returns an empty ImageResult and nil error; set Result / Err to script a
// scenario.
//
// FakeImageGenerator is not concurrency-safe: tests drive it single-threaded.
// It is a test stand-in and must never be used to persist or send anything.
type FakeImageGenerator struct {
	// Result is returned by Generate when Err is nil.
	Result ImageResult
	// Err is returned by Generate when non-nil (typically a *driver.ResponseInvalidError
	// or *driver.NetworkError to exercise mapImageError).
	Err error

	// Calls records every prompt passed to Generate, in order.
	Calls []string
}

// Generate implements ImageGenerator. It records the prompt and returns the
// configured result or error; it never sends anything.
func (f *FakeImageGenerator) Generate(_ context.Context, prompt string) (ImageResult, error) {
	f.Calls = append(f.Calls, prompt)
	if f.Err != nil {
		return ImageResult{}, f.Err
	}
	return f.Result, nil
}

// fakeImageStore is the in-memory ImageStore stand-in for the D16 annex
// injection boundary. It records stored bytes / fetched URLs and returns
// scripted references. It never touches a bucket or ledger.
type fakeImageStore struct {
	Stored Stored
	Err    error

	storedBytes [][]byte
	fetchedURLs []string
}

func (f *fakeImageStore) StoreGenerated(_ context.Context, _ int64, data []byte) (Stored, error) {
	f.storedBytes = append(f.storedBytes, append([]byte(nil), data...))
	if f.Err != nil {
		return Stored{}, f.Err
	}
	return f.Stored, nil
}

func (f *fakeImageStore) FetchRemote(_ context.Context, _ int64, url string) (Stored, error) {
	f.fetchedURLs = append(f.fetchedURLs, url)
	if f.Err != nil {
		return Stored{}, f.Err
	}
	return f.Stored, nil
}

var _ ImageGenerator = (*FakeImageGenerator)(nil)
var _ ImageStore = (*fakeImageStore)(nil)
