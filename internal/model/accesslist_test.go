package model

import (
	"errors"
	"strings"
	"testing"
)

func goodList() AccessList {
	return AccessList{Name: "lan", Users: []AccessListUser{{Username: "alice", PasswordHash: "x"}}, Rules: []string{"192.168.0.0/16"}}
}

func TestAccessListValidate(t *testing.T) {
	l := goodList()
	l.Normalize()
	if err := l.Validate(); err != nil {
		t.Fatalf("baseline invalid: %v", err)
	}
	empty := AccessList{Name: "open"}
	if err := empty.Validate(); err != nil {
		t.Errorf("an empty list must be valid: %v", err)
	}
	cases := []struct {
		name, field, msg string
		mutate           func(*AccessList)
	}{
		{"empty name", "name", "required", func(l *AccessList) { l.Name = "" }},
		{"long name", "name", "at most 64", func(l *AccessList) { l.Name = strings.Repeat("a", 65) }},
		{"empty user", "users", "required", func(l *AccessList) { l.Users[0].Username = "" }},
		{"colon user", "users", "colon", func(l *AccessList) { l.Users[0].Username = "a:b" }},
		{"template user", "users", "{{", func(l *AccessList) { l.Users[0].Username = `{{ env "HOME" }}` }},
		{"control user", "users", "control", func(l *AccessList) { l.Users[0].Username = "a\nb" }},
		{"long user", "users", "at most 64", func(l *AccessList) { l.Users[0].Username = strings.Repeat("a", 65) }},
		{"duplicate user", "users", "twice", func(l *AccessList) { l.Users = append(l.Users, l.Users[0]) }},
		{"bad cidr", "rules", "not a valid", func(l *AccessList) { l.Rules = []string{"10.0.0.0/33"} }},
		{"word", "rules", "not a valid", func(l *AccessList) { l.Rules = []string{"lan"} }},
		{"zone", "rules", "not a valid", func(l *AccessList) { l.Rules = []string{"fe80::1%eth0/64"} }},
		{"duplicate rule", "rules", "twice", func(l *AccessList) { l.Rules = []string{"10.0.0.0/8", "10.1.2.3/8"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			l := goodList()
			l.Users = append([]AccessListUser(nil), l.Users...)
			tc.mutate(&l)
			l.Normalize()
			var ve *ValidationError
			if err := l.Validate(); !errors.As(err, &ve) || ve.Field != tc.field || !strings.Contains(ve.Message, tc.msg) {
				t.Fatalf("Validate() = %v, want field %q containing %q", err, tc.field, tc.msg)
			}
		})
	}
}

func TestAccessListNormalizeRules(t *testing.T) {
	l := AccessList{Name: " x ", Rules: []string{" 192.168.1.77/24 ", "10.0.0.1", "2001:db8::1", "::ffff:1.2.3.4"}}
	l.Normalize()
	want := []string{"192.168.1.0/24", "10.0.0.1/32", "2001:db8::1/128", "1.2.3.4/32"}
	if l.Name != "x" || strings.Join(l.Rules, ",") != strings.Join(want, ",") {
		t.Errorf("got %q %v, want %v", l.Name, l.Rules, want)
	}
}
