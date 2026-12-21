package truenasstore

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestBuildNoCloudISOContainsPVDAndSeedPayloads(t *testing.T) {
	meta := []byte("instance-id: vm-1\nlocal-hostname: runner-1\n")
	user := []byte("#cloud-config\nruncmd:\n  - [echo, ok]\n")

	iso, err := BuildNoCloudISO(meta, user)
	if err != nil {
		t.Fatalf("BuildNoCloudISO failed: %v", err)
	}
	if len(iso)%isoSectorSize != 0 {
		t.Fatalf("ISO length %d is not sector-aligned", len(iso))
	}
	pvd := iso[16*isoSectorSize : 17*isoSectorSize]
	if pvd[0] != 0x01 || string(pvd[1:6]) != "CD001" {
		t.Fatalf("invalid PVD header: type=%d id=%q", pvd[0], string(pvd[1:6]))
	}
	if got := string(bytes.TrimRight(pvd[40:72], " ")); got != "cidata" {
		t.Fatalf("volume ID = %q, want %q", got, "cidata")
	}
	if got := binary.LittleEndian.Uint32(pvd[80:84]); int(got)*isoSectorSize != len(iso) {
		t.Fatalf("volume space size sectors = %d, want %d", got, len(iso)/isoSectorSize)
	}
	term := iso[17*isoSectorSize : 18*isoSectorSize]
	if term[0] != 0xFF || string(term[1:6]) != "CD001" {
		t.Fatalf("invalid volume descriptor terminator")
	}
	rootDir := iso[20*isoSectorSize : 21*isoSectorSize]
	if !bytes.Contains(rootDir, []byte("META-DATA;1")) || !bytes.Contains(rootDir, []byte("USER-DATA;1")) {
		t.Fatalf("root directory missing expected NoCloud filenames")
	}
	if !bytes.Contains(iso, meta) || !bytes.Contains(iso, user) {
		t.Fatalf("ISO missing staged meta-data or user-data payload")
	}
}
