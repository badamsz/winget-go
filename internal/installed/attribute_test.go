package installed

import (
	"reflect"
	"testing"

	"winget-go/internal/platform"
)

func arp(key, keyName, name, publisher string) platform.ARPEntry {
	return platform.ARPEntry{Key: key, KeyName: keyName, DisplayName: name, Publisher: publisher}
}

func keys(es []platform.ARPEntry) []string {
	var out []string
	for _, e := range es {
		out = append(out, e.Key)
	}
	return out
}

// The diffs below were recorded during a real `upgrade --all`, while other
// software updated itself in the background.
func TestAttributeDropsConcurrentChanges(t *testing.T) {
	cases := []struct {
		name   string
		expect Expect
		diff   []platform.ARPEntry
		want   []string
	}{
		{
			name:   "unrelated runtime during Dropbox",
			expect: Expect{Names: []string{"Dropbox"}, Publishers: []string{"Dropbox, Inc."}},
			diff: []platform.ARPEntry{
				arp(`Machine\X64\{380BFD91-E332-5468-ADD4-3FFA56E40EEE}`, "{380BFD91-E332-5468-ADD4-3FFA56E40EEE}", "Dropbox", "Dropbox, Inc."),
				arp(`Machine\X86\{D1A048D9-456E-498F-A5DA-EF0FD2D3ED4E}`, "{D1A048D9-456E-498F-A5DA-EF0FD2D3ED4E}", "Microsoft Windows Desktop Runtime 10.0.16 (x64)", "Microsoft Corporation"),
			},
			want: []string{`Machine\X64\{380BFD91-E332-5468-ADD4-3FFA56E40EEE}`},
		},
		{
			name:   "launcher self-update during VS Code",
			expect: Expect{Names: []string{"Microsoft Visual Studio Code"}, Publishers: []string{"Microsoft Corporation"}},
			diff: []platform.ARPEntry{
				arp(`Machine\X64\{EA457B21-F73E-494C-ACAB-524FDE069978}_is1`, "{EA457B21-F73E-494C-ACAB-524FDE069978}_is1", "Microsoft Visual Studio Code", "Microsoft Corporation"),
				arp(`Machine\X86\{D0769F44-D459-450F-B084-CAE38062C75B}`, "{D0769F44-D459-450F-B084-CAE38062C75B}", "Epic Games Launcher", "Epic Games, Inc."),
			},
			want: []string{`Machine\X64\{EA457B21-F73E-494C-ACAB-524FDE069978}_is1`},
		},
		{
			name:   "nothing related: record nothing",
			expect: Expect{Names: []string{"Bambu Studio"}, Publishers: []string{"Bambulab"}},
			diff: []platform.ARPEntry{
				arp(`Machine\X86\Vivaldi`, "Vivaldi", "Vivaldi", "Vivaldi Technologies AS."),
				arp(`Machine\X86\{EB2540B7-6640-428F-8549-2E31F0E50334}`, "{EB2540B7-6640-428F-8549-2E31F0E50334}", "Microsoft .NET 10.0.16 - Windows Server Hosting", "Microsoft Corporation"),
			},
			want: nil,
		},
		{
			name:   "name prefix (IDrive version 7.0.1.25)",
			expect: Expect{Names: []string{"IDrive"}, Publishers: []string{"IDrive Inc."}},
			diff: []platform.ARPEntry{
				arp(`Machine\X64\{2F3DBD1F-4A59-4A04-ABCF-CCF2411DE1FD}`, "{2F3DBD1F-4A59-4A04-ABCF-CCF2411DE1FD}", "Microsoft GameInput", "Microsoft Corporation"),
				arp(`Machine\X86\IDrive_is1`, "IDrive_is1", "IDrive version 7.0.1.25", "IDrive Inc."),
			},
			want: []string{`Machine\X86\IDrive_is1`},
		},
		{
			name: "declared AppsAndFeaturesEntries name and product code",
			expect: Expect{
				Names:        []string{"Thunderbird", "Mozilla Maintenance Service"},
				Publishers:   []string{"Mozilla"},
				ProductCodes: []string{"Mozilla Thunderbird 162.0 (x64 en-US)"},
			},
			diff: []platform.ARPEntry{
				arp(`Machine\X64\Mozilla Thunderbird 162.0 (x64 en-US)`, "Mozilla Thunderbird 162.0 (x64 en-US)", "Mozilla Thunderbird (x64 en-US)", "Mozilla"),
				arp(`Machine\X64\MozillaMaintenanceService`, "MozillaMaintenanceService", "Mozilla Maintenance Service", "Mozilla"),
				arp(`Machine\X64\{208B579B-DDF9-5685-A3E7-718EBAF14B7E}`, "{208B579B-DDF9-5685-A3E7-718EBAF14B7E}", "Tailscale", "Tailscale Inc."),
			},
			want: []string{`Machine\X64\Mozilla Thunderbird 162.0 (x64 en-US)`, `Machine\X64\MozillaMaintenanceService`},
		},
		{
			name:   "key already recorded (legacy format) is kept",
			expect: Expect{Names: []string{"Something Else"}, PriorKeys: []string{`HKLM\Foo_is1`}},
			diff:   []platform.ARPEntry{arp(`Machine\X64\Foo_is1`, "Foo_is1", "Renamed Product", "")},
			want:   []string{`Machine\X64\Foo_is1`},
		},
		{
			name:   "short names only match exactly",
			expect: Expect{Names: []string{"Go"}},
			diff: []platform.ARPEntry{
				arp(`Machine\X64\Go`, "Go", "Go Programming Language amd64 go1.27.4", "https://go.dev"),
				arp(`Machine\X64\Goo`, "Goo", "Google Chrome", "Google LLC"),
			},
			want: nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := keys(Attribute(c.diff, c.expect)); !reflect.DeepEqual(got, c.want) {
				t.Errorf("Attribute() = %q want %q", got, c.want)
			}
		})
	}
}

func TestAttributeStripsPublisherPrefix(t *testing.T) {
	x := Expect{Names: []string{"Visual Studio Code"}, Publishers: []string{"Microsoft Corporation"}}
	diff := []platform.ARPEntry{arp(`Machine\X64\vscode`, "vscode", "Microsoft Visual Studio Code", "Microsoft Corporation")}
	if got := Attribute(diff, x); len(got) != 1 {
		t.Errorf("publisher-prefixed name not attributed: %v", got)
	}
	// ...but the publisher alone is not enough.
	diff = []platform.ARPEntry{arp(`Machine\X64\teams`, "teams", "Microsoft Teams", "Microsoft Corporation")}
	if got := Attribute(diff, x); len(got) != 0 {
		t.Errorf("same-publisher product attributed: %v", got)
	}
}
