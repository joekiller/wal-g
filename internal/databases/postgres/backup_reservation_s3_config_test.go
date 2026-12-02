//go:build storage_s3 || !(storage_azure || storage_fs || storage_gcs || storage_oss || storage_sh || storage_swift)

package postgres

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/require"
	"github.com/wal-g/wal-g/internal"
	"github.com/wal-g/wal-g/pkg/storages/storage"
	"github.com/wal-g/wal-g/utility"
)

func TestBackupNameReservationS3ConditionalWritesDisabled(t *testing.T) {
	marker := path.Join(backupReservationsPath, utility.BaseBackupPath, reservationTestName+".json")
	var conditionalPuts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && r.URL.Path == "/bucket/archive/"+marker && r.Header.Get("If-None-Match") == "*" {
			conditionalPuts.Add(1)
			w.WriteHeader(http.StatusNotImplemented)
			_, _ = fmt.Fprint(w, "<Error><Code>NotImplemented</Code></Error>")
			return
		}
		if r.Method != http.MethodPut || r.URL.Path != "/bucket/archive/wal" || r.Header.Get("If-None-Match") != "" {
			t.Errorf("unexpected request: %s %s (If-None-Match: %q)", r.Method, r.URL.Path, r.Header.Get("If-None-Match"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	config := viper.New()
	config.AutomaticEnv()
	require.NoError(t, config.MergeConfigMap(map[string]any{
		"WALG_S3_PREFIX": "s3://bucket/archive",
		"AWS_ENDPOINT":   server.URL, "AWS_REGION": "us-east-1",
		"AWS_ACCESS_KEY_ID": "test", "AWS_SECRET_ACCESS_KEY": "test",
		"AWS_S3_FORCE_PATH_STYLE": "true", "UPLOAD_CONCURRENCY": "1", "WALG_S3_MAX_RETRIES": "0",
	}))
	t.Setenv("WALG_S3_CONDITIONAL_WRITES", "")
	defaultStorage, err := internal.ConfigureStorageForSpecificConfig(t.Context(), config)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, defaultStorage.Close()) })
	root := defaultStorage.RootFolder()
	require.True(t, storage.SupportsCreateObject(root))
	require.ErrorContains(t, reserveBackupName(t.Context(), root, utility.BaseBackupPath, reservationTestName), "NotImplemented")

	t.Setenv("WALG_S3_CONDITIONAL_WRITES", "false")
	compatibleStorage, err := internal.ConfigureStorageForSpecificConfig(t.Context(), config)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, compatibleStorage.Close()) })
	root = compatibleStorage.RootFolder()
	require.False(t, storage.SupportsCreateObject(root))
	require.False(t, storage.SupportsCreateObject(root.GetSubFolder("nested")))
	require.True(t, storage.SupportsCreateObject(defaultStorage.RootFolder()))
	require.NoError(t, reserveBackupName(t.Context(), root, utility.BaseBackupPath, reservationTestName))
	require.Error(t, storage.CreateObject(t.Context(), root, marker, nil))
	require.NoError(t, root.PutObject(t.Context(), "wal", strings.NewReader("payload")))
	require.EqualValues(t, 1, conditionalPuts.Load())
}
