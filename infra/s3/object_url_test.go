package s3

import "testing"

func TestObjectURLEscapesKeyOnce(t *testing.T) {
	for _, tc := range []struct {
		name      string
		pathStyle bool
		want      string
	}{
		{"path", true, "https://storage.example:8443/base%2Fpath/media/dir/a%20b/%E7%8C%AB%25%23.png"},
		{"virtual-host", false, "https://media.storage.example:8443/base%2Fpath/dir/a%20b/%E7%8C%AB%25%23.png"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &Client{publicEndpoint: "https://storage.example:8443/base%2Fpath", bucket: "media", usePathStyle: tc.pathStyle}
			if got := client.ObjectURL("/dir/a b/猫%#.png"); got != tc.want {
				t.Fatalf("ObjectURL = %q, want %q", got, tc.want)
			}
		})
	}
}
