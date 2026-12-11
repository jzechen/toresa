/**
 * @Time: 2023/10/30 18:48
 * @Author: jzechen
 * @File: sina_test.go
 * @Software: GoLand toresa
 */

package sina

import (
	"os"
	"testing"

	"github.com/jzechen/toresa/pkg/manager/config"
	"github.com/jzechen/toresa/pkg/manager/contants"
)

const DrivePath = "/home/jze/go/src/toresa/browser"

func Test_getCookieStr(t *testing.T) {
	// 依赖本机浏览器驱动目录（原为另一台机器的硬编码路径），无 TORESA_TEST_DRIVE 时跳过。
	if _, err := os.Stat(DrivePath); err != nil {
		if os.Getenv("TORESA_TEST_DRIVE") == "" {
			t.Skipf("drive path %s not available and TORESA_TEST_DRIVE not set, skipping", DrivePath)
		}
		t.Skipf("drive path %s not available, set TORESA_TEST_DRIVE to a valid path to run", DrivePath)
	}
	type args struct {
		dc       *config.DriveConfig
		userName string
		password string
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		// Add test cases.
		{
			name: "test one",
			args: args{
				dc: &config.DriveConfig{
					Type: contants.DefaultDriveType,
					Path: DrivePath, // input the path of your browse drive for the test
					Port: contants.DefaultDrivePort,
				},
				userName: "userName",
				password: "password",
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := getCookieStr(tt.args.dc, tt.args.userName, tt.args.password)
			if (err != nil) != tt.wantErr {
				t.Fatalf("getCookieStr() error = %v, wantErr %v", err, tt.wantErr)
			}
			t.Logf("cookie: %s", got)
		})
	}
}
