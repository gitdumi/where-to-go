package sites

import "testing"

func TestImageSourceUnwrapsCDNProxy(t *testing.T) {
	cases := map[string]string{
		"https://imgcdn3.iabilet.ro/3dRF=/506x716/center/middle/filters:no_upscale%28%29/https%3A%2F%2Fstatic3.iabilet.ro%2Fimg%2Fdb%2Fevent%2F01%2Fd9%2Ffb%2F00000446866-f5a9.jpg": "https://static3.iabilet.ro/img/db/event/01/d9/fb/00000446866-f5a9.jpg",
		"https://eventbook.ro/wp-content/uploads/poster.jpg":                                     "https://eventbook.ro/wp-content/uploads/poster.jpg",
		"https://imgcdn3.iabilet.ro/k=/506x716/x/https%3a%2f%2fstatic3.iabilet.ro%2Fimg%2Fa.jpg": "https://static3.iabilet.ro/img/a.jpg",
		"": "",
	}
	for in, want := range cases {
		if got := imageSource(in); got != want {
			t.Errorf("imageSource(%q) = %q, want %q", in, got, want)
		}
	}
}
