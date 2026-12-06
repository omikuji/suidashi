package main

import (
	"bufio"
	"strings"
	"testing"

	"github.com/omikuji/suidashi/device"
)

func cands() []device.Candidate {
	return []device.Candidate{
		{Key: "serial:A", Label: "HERO13 Black"},
		{Key: "volume:disk4", Label: "CD-ROM \"PHOTOS\""},
	}
}

func keys(cs []device.Candidate) string {
	var k []string
	for _, c := range cs {
		k = append(k, c.Key)
	}
	return strings.Join(k, ",")
}

func TestChoose(t *testing.T) {
	tests := []struct {
		name        string
		key         string
		all         bool
		interactive bool
		input       string
		want        string
		wantErr     string
	}{
		{name: "key", key: "volume:disk4", want: "volume:disk4"},
		{name: "unknown key", key: "nope", wantErr: `no device "nope"`},
		{name: "all flag", all: true, want: "serial:A,volume:disk4"},
		{name: "not a terminal lists devices", wantErr: "volume:disk4"},
		{name: "pick by number", interactive: true, input: "2\n", want: "volume:disk4"},
		{name: "retry after bad input", interactive: true, input: "9\nx\n1\n", want: "serial:A"},
		{name: "all", interactive: true, input: "a\n", want: "serial:A,volume:disk4"},
		{name: "quit", interactive: true, input: "q\n", wantErr: "nothing selected"},
		{name: "end of input", interactive: true, input: "", wantErr: "nothing selected"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			stdin = bufio.NewReader(strings.NewReader(tc.input))
			got, err := choose(cands(), tc.key, tc.all, tc.interactive)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if keys(got) != tc.want {
				t.Fatalf("got %s, want %s", keys(got), tc.want)
			}
		})
	}
}

func TestChooseSingleDeviceNeedsNoQuestion(t *testing.T) {
	stdin = bufio.NewReader(strings.NewReader(""))
	got, err := choose(cands()[:1], "", false, true)
	if err != nil || keys(got) != "serial:A" {
		t.Fatalf("got %v, %v", keys(got), err)
	}
}
