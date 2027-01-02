package auth

import (
	"crypto/tls"
	"fmt"
	"log"
	"slices"
	"strings"

	"github.com/go-ldap/ldap/v3"
)

type LDAPConfig struct {
	Host         string
	Port         int
	UseTLS       bool
	StartTLS     bool
	SkipVerify   bool
	BindDN       string
	BindPassword string
	BaseDN       string
	UserFilter   string
	GroupFilter  string
	GroupBaseDN  string
}

func (c *LDAPConfig) IsConfigured() bool {
	return c.Host != "" && c.BaseDN != ""
}

func (c *LDAPConfig) serverURL() string {
	scheme := "ldap"
	if c.UseTLS {
		scheme = "ldaps"
	}
	port := c.Port
	if port == 0 {
		if c.UseTLS {
			port = 636
		} else {
			port = 389
		}
	}
	return fmt.Sprintf("%s://%s:%d", scheme, c.Host, port)
}

func ldapAuthenticate(config *LDAPConfig, username, password string) (bool, bool, error) {
	if !config.IsConfigured() {
		return false, false, fmt.Errorf("LDAP not configured")
	}

	conn, err := ldap.DialURL(config.serverURL())
	if err != nil {
		return false, false, fmt.Errorf("LDAP connection failed: %w", err)
	}
	defer conn.Close()

	if config.StartTLS {
		tlsConfig := &tls.Config{
			InsecureSkipVerify: config.SkipVerify,
			ServerName:         config.Host,
		}
		if err := conn.StartTLS(tlsConfig); err != nil {
			return false, false, fmt.Errorf("LDAP StartTLS failed: %w", err)
		}
	}

	if config.BindDN != "" {
		if err := conn.Bind(config.BindDN, config.BindPassword); err != nil {
			return false, false, fmt.Errorf("LDAP service bind failed: %w", err)
		}
	}

	userFilter := config.UserFilter
	if userFilter == "" {
		userFilter = "(sAMAccountName=%s)"
	}
	filter := fmt.Sprintf(userFilter, ldap.EscapeFilter(username))

	searchRequest := ldap.NewSearchRequest(
		config.BaseDN,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 1, 0, false,
		filter,
		[]string{"dn", "memberOf"},
		nil,
	)

	result, err := conn.Search(searchRequest)
	if err != nil {
		return false, false, fmt.Errorf("LDAP user search failed: %w", err)
	}

	if len(result.Entries) == 0 {
		return false, false, nil
	}

	userDN := result.Entries[0].DN

	if err := conn.Bind(userDN, password); err != nil {
		log.Printf("LDAP: Authentication failed for user %s", username)
		return false, false, nil
	}

	log.Printf("LDAP: User %s authenticated successfully (DN: %s)", username, userDN)

	group := strings.TrimSpace(config.GroupFilter)
	if group == "" {
		return true, false, nil
	}
	isAdmin := slices.ContainsFunc(result.Entries[0].GetAttributeValues("memberOf"), func(membership string) bool {
		return isGroup(membership, group)
	})
	if !isAdmin {
		isAdmin = searchGroup(conn, config, group, userDN)
	}
	if isAdmin {
		log.Printf("LDAP: User %s is a member of admin group", username)
	}
	return true, isAdmin, nil
}

func isGroup(membership, group string) bool {
	member, err := ldap.ParseDN(membership)
	if err != nil || len(member.RDNs) == 0 {
		return false
	}
	if !strings.Contains(group, "=") {
		first := member.RDNs[0].Attributes
		return len(first) == 1 && strings.EqualFold(first[0].Value, group)
	}
	wanted, err := ldap.ParseDN(strings.TrimSuffix(strings.TrimPrefix(group, "("), ")"))
	if err != nil || len(wanted.RDNs) == 0 || len(wanted.RDNs) > len(member.RDNs) {
		return false
	}
	for i, part := range wanted.RDNs {
		if !part.EqualFold(member.RDNs[i]) {
			return false
		}
	}
	return true
}

func searchGroup(conn *ldap.Conn, config *LDAPConfig, group, userDN string) bool {
	baseDN := config.GroupBaseDN
	if baseDN == "" {
		baseDN = config.BaseDN
	}
	filter := group
	switch {
	case !strings.Contains(group, "="):
		filter = "cn=" + ldap.EscapeFilter(group)
	case isWholeDN(group):
		return groupHolds(conn, group, ldap.ScopeBaseObject, "(objectClass=*)", config, userDN)
	}
	if !strings.HasPrefix(filter, "(") {
		filter = "(" + filter + ")"
	}
	return groupHolds(conn, baseDN, ldap.ScopeWholeSubtree, filter, config, userDN)
}

func isWholeDN(group string) bool {
	if strings.HasPrefix(group, "(") {
		return false
	}
	dn, err := ldap.ParseDN(group)
	return err == nil && len(dn.RDNs) > 1
}

func groupHolds(conn *ldap.Conn, baseDN string, scope int, filter string, config *LDAPConfig, userDN string) bool {
	if config.BindDN != "" {
		if err := conn.Bind(config.BindDN, config.BindPassword); err != nil {
			log.Printf("LDAP: cannot check the admin group: %v", err)
			return false
		}
	}
	found, err := conn.Search(ldap.NewSearchRequest(
		baseDN, scope, ldap.NeverDerefAliases, 1, 0, false,
		fmt.Sprintf("(&%s(member=%s))", filter, ldap.EscapeFilter(userDN)),
		[]string{"dn"}, nil,
	))
	if err != nil {
		log.Printf("LDAP: cannot check the admin group: %v", err)
		return false
	}
	return len(found.Entries) > 0
}
