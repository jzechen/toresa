/**
 * @Time: 2026/12/16
 * @Author: jzechen
 * @File: limitread_test.go
 * @Software: GoLand toresa
 */

package limitread_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/jzechen/toresa/pkg/common/limitread"
	"github.com/stretchr/testify/require"
)

type errReader struct{}

func (errReader) Read(p []byte) (int, error) { return 0, errors.New("boom") }

func TestReadWithinLimit(t *testing.T) {
	data, err := limitread.Read(strings.NewReader("hello"), 8)
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
}

func TestReadExactlyLimit(t *testing.T) {
	data, err := limitread.Read(strings.NewReader("hello"), 5)
	require.NoError(t, err)
	require.Equal(t, "hello", string(data))
}

func TestReadOverLimit(t *testing.T) {
	_, err := limitread.Read(strings.NewReader("hello world"), 5)
	require.ErrorContains(t, err, "exceeds")
	var over *limitread.OverLimitError
	require.ErrorAs(t, err, &over)
	require.Equal(t, int64(5), over.Limit)
}

func TestReadReaderErrorPropagates(t *testing.T) {
	_, err := limitread.Read(errReader{}, 5)
	require.ErrorContains(t, err, "boom")
}
