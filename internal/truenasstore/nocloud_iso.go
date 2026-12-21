package truenasstore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

const (
	isoSectorSize = 2048
	noCloudVolID  = "cidata"
)

// BuildNoCloudISO constructs a minimal ISO9660 image with volume label "cidata"
// containing meta-data and user-data at the root directory for cloud-init NoCloud.
func BuildNoCloudISO(metaData, userData []byte) ([]byte, error) {
	if len(metaData) == 0 && len(userData) == 0 {
		return nil, errors.New("NoCloud seed requires meta-data or user-data")
	}

	metaSectors := sectorCount(len(metaData))
	userSectors := sectorCount(len(userData))
	const (
		pvdSector      = 16
		termSector     = 17
		pathLSector    = 18
		pathMSector    = 19
		rootDirSector  = 20
		metaDataSector = 21
	)
	userDataSector := metaDataSector + metaSectors
	totalSectors := userDataSector + userSectors

	buf := make([]byte, totalSectors*isoSectorSize)

	// Sector 16: Primary Volume Descriptor.
	pvd := buf[pvdSector*isoSectorSize : (pvdSector+1)*isoSectorSize]
	pvd[0] = 0x01
	copy(pvd[1:6], "CD001")
	pvd[6] = 0x01
	fillISOString(pvd[8:40], "LINUX")
	fillISOString(pvd[40:72], noCloudVolID)
	putBoth32(pvd[80:88], uint32(totalSectors))
	putBoth16(pvd[120:124], 1)
	putBoth16(pvd[124:128], 1)
	putBoth16(pvd[128:132], isoSectorSize)
	putBoth32(pvd[132:140], 10) // Path table size
	binary.LittleEndian.PutUint32(pvd[140:144], pathLSector)
	binary.BigEndian.PutUint32(pvd[148:152], pathMSector)
	writeDirRecord(pvd[156:190], rootDirSector, isoSectorSize, 0x02, []byte{0x00})
	for i := 190; i < 881; i++ {
		pvd[i] = ' '
	}
	pvd[881] = 0x01

	// Sector 17: Volume Descriptor Set Terminator.
	term := buf[termSector*isoSectorSize : (termSector+1)*isoSectorSize]
	term[0] = 0xFF
	copy(term[1:6], "CD001")
	term[6] = 0x01

	// Sector 18: Type-L Path Table.
	pathL := buf[pathLSector*isoSectorSize : (pathLSector+1)*isoSectorSize]
	pathL[0] = 1
	pathL[1] = 0
	binary.LittleEndian.PutUint32(pathL[2:6], rootDirSector)
	binary.LittleEndian.PutUint16(pathL[6:8], 1)
	pathL[8] = 0x00

	// Sector 19: Type-M Path Table.
	pathM := buf[pathMSector*isoSectorSize : (pathMSector+1)*isoSectorSize]
	pathM[0] = 1
	pathM[1] = 0
	binary.BigEndian.PutUint32(pathM[2:6], rootDirSector)
	binary.BigEndian.PutUint16(pathM[6:8], 1)
	pathM[8] = 0x00

	// Sector 20: Root Directory entries (., .., META-DATA;1, USER-DATA;1).
	// Standard Linux isofs default map=normal lowercases ISO9660 names and strips ;1.
	rootDir := buf[rootDirSector*isoSectorSize : (rootDirSector+1)*isoSectorSize]
	off := 0
	off += writeDirRecord(rootDir[off:], rootDirSector, isoSectorSize, 0x02, []byte{0x00})
	off += writeDirRecord(rootDir[off:], rootDirSector, isoSectorSize, 0x02, []byte{0x01})
	off += writeDirRecord(rootDir[off:], metaDataSector, uint32(len(metaData)), 0x00, []byte("META-DATA;1"))
	off += writeDirRecord(rootDir[off:], uint32(userDataSector), uint32(len(userData)), 0x00, []byte("USER-DATA;1"))
	if off > isoSectorSize {
		return nil, fmt.Errorf("root directory overflow: %d > %d", off, isoSectorSize)
	}

	copy(buf[metaDataSector*isoSectorSize:], metaData)
	copy(buf[userDataSector*isoSectorSize:], userData)
	return buf, nil
}

func sectorCount(n int) int {
	if n <= 0 {
		return 1
	}
	return (n + isoSectorSize - 1) / isoSectorSize
}

func fillISOString(dst []byte, s string) {
	for i := range dst {
		dst[i] = ' '
	}
	copy(dst, strings.ToUpper(s))
	if strings.EqualFold(s, noCloudVolID) {
		copy(dst, noCloudVolID)
	}
}

func putBoth16(dst []byte, v uint16) {
	binary.LittleEndian.PutUint16(dst[0:2], v)
	binary.BigEndian.PutUint16(dst[2:4], v)
}

func putBoth32(dst []byte, v uint32) {
	binary.LittleEndian.PutUint32(dst[0:4], v)
	binary.BigEndian.PutUint32(dst[4:8], v)
}

func writeDirRecord(dst []byte, extentSector, dataLen uint32, flags byte, name []byte) int {
	recLen := 33 + len(name)
	if recLen%2 == 1 {
		recLen++
	}
	rec := bytes.Repeat([]byte{0}, recLen)
	rec[0] = byte(recLen)
	rec[1] = 0 // Extended attribute record length
	putBoth32(rec[2:10], extentSector)
	putBoth32(rec[10:18], dataLen)
	// Recording date/time: 2026-01-01 00:00:00 UTC
	rec[18] = 126
	rec[19] = 1
	rec[20] = 1
	rec[25] = flags
	putBoth16(rec[28:32], 1) // Volume sequence number
	rec[32] = byte(len(name))
	copy(rec[33:33+len(name)], name)
	copy(dst, rec)
	return recLen
}
