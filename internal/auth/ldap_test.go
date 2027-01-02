package auth

import "testing"

func TestIsGroup(t *testing.T) {
	const membership = "CN=bootimus-admins,OU=Groups,DC=example,DC=com"
	cases := map[string]bool{
		"cn=bootimus-admins":                               true,
		"(cn=bootimus-admins)":                             true,
		"bootimus-admins":                                  true,
		"cn=bootimus-admins,ou=groups":                     true,
		"cn=bootimus-admins,ou=groups,dc=example,dc=com":   true,
		"cn=Bootimus-Admins, ou=Groups, dc=example,dc=com": true,
		"cn=bootimus":                                      false,
		"bootimus":                                         false,
		"cn=admins":                                        false,
		"ou=groups":                                        false,
		"dc=com":                                           false,
		"cn=bootimus-admins,ou=other,dc=example,dc=com": false,
		"cn=bootimus-admins-readonly":                   false,
	}
	for group, want := range cases {
		if got := isGroup(membership, group); got != want {
			t.Errorf("isGroup(%q) = %v, want %v", group, got, want)
		}
	}
	if isGroup("CN=bootimus-admins-readonly,OU=Groups,DC=example,DC=com", "cn=bootimus-admins") {
		t.Error("a group whose name only starts with the admin group matched")
	}
	if isGroup("CN=staff,OU=cn\\=bootimus-admins,DC=example,DC=com", "cn=bootimus-admins") {
		t.Error("a folder that mentions the admin group matched")
	}
}
