package cli

import (
	"context"
	"io"
	"os"
	"runtime"
)

func readPayload(ctx context.Context, in io.Reader) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if file, ok := in.(*os.File); ok {
		info, err := file.Stat()
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			return io.ReadAll(file)
		}
		// The Windows console reader opens CONIN$, which would bypass redirected
		// stdin. Close the actual input handle on cancellation instead.
		if runtime.GOOS == "windows" && !isTTYReader(file) {
			return readWindowsPipe(ctx, file)
		}
	}

	reader, closeInput, err := cancellableInput(ctx, in)
	if err != nil {
		return nil, err
	}
	defer closeInput()
	data, err := io.ReadAll(reader)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	return data, err
}

func readWindowsPipe(ctx context.Context, file *os.File) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	read := make(chan result, 1)
	go func() {
		data, err := io.ReadAll(file)
		read <- result{data: data, err: err}
	}()
	select {
	case outcome := <-read:
		return outcome.data, outcome.err
	case <-ctx.Done():
		_ = file.Close()
		return nil, ctx.Err()
	}
}

func (a *app) payloadError(mode string, err error) error {
	if diagnostic, ok := a.contextDiagnostic(err); ok {
		return a.reportDiagnostic(mode, diagnostic)
	}
	return a.fail(mode, 2, "validation_error", err.Error(), nil)
}
