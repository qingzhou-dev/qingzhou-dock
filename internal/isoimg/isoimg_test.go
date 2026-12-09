package isoimg

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"unicode/utf16"
)

func setUDFTag(buf []byte, tagID uint16, location uint32) {
	binary.LittleEndian.PutUint16(buf[0:2], tagID)
	binary.LittleEndian.PutUint16(buf[2:4], 3)
	binary.LittleEndian.PutUint32(buf[12:16], location)
	var sum uint8
	for i := 0; i < 16; i++ {
		if i != 4 {
			sum += buf[i]
		}
	}
	buf[4] = sum
}

func encodeCS0ASCII(s string) []byte {
	out := make([]byte, 1+len(s))
	out[0] = 8
	copy(out[1:], s)
	return out
}

func encodeCS0UTF16BE(s string) []byte {
	u := utf16.Encode([]rune(s))
	out := make([]byte, 1+len(u)*2)
	out[0] = 16
	for i, c := range u {
		binary.BigEndian.PutUint16(out[1+i*2:], c)
	}
	return out
}

func makeFID(nameBytes []byte, isDir bool, icbBlock uint32, icbPartRef uint16) []byte {
	rawLen := 38 + len(nameBytes)
	padded := ((rawLen + 3) / 4) * 4
	buf := make([]byte, padded)
	if isDir {
		buf[18] = 0x02
	}
	buf[19] = byte(len(nameBytes))
	binary.LittleEndian.PutUint32(buf[20:24], 2048)
	binary.LittleEndian.PutUint32(buf[24:28], icbBlock)
	binary.LittleEndian.PutUint16(buf[28:30], icbPartRef)
	copy(buf[38:], nameBytes)
	setUDFTag(buf, 257, 0)
	return buf
}

func makeEFE(fileType uint8, adType uint16, infoLen uint64, ad []byte, blockLoc uint32) []byte {
	buf := make([]byte, 2048)
	binary.LittleEndian.PutUint16(buf[16:18], 4)
	buf[27] = fileType
	binary.LittleEndian.PutUint16(buf[34:36], adType)
	binary.LittleEndian.PutUint64(buf[56:64], infoLen)
	binary.LittleEndian.PutUint32(buf[212:216], uint32(len(ad)))
	copy(buf[216:], ad)
	setUDFTag(buf, 266, blockLoc)
	return buf
}

func TestParseUDF250WithMetadataPartitionAndMultiExtents(t *testing.T) {
	const sector = 2048
	const partStart = 300
	const totalSectors = 400
	img := make([]byte, totalSectors*sector)

	// AVDP at sector 256 -> Main VDS at sector 32 (4 sectors)
	avdp := img[256*sector : 257*sector]
	binary.LittleEndian.PutUint32(avdp[16:20], 4*sector)
	binary.LittleEndian.PutUint32(avdp[20:24], 32)
	setUDFTag(avdp, 2, 256)

	// VDS sector 32: Partition Descriptor (partition 0 starts at sector 300)
	pd := img[32*sector : 33*sector]
	binary.LittleEndian.PutUint16(pd[22:24], 0)
	binary.LittleEndian.PutUint32(pd[188:192], partStart)
	binary.LittleEndian.PutUint32(pd[192:196], 100)
	setUDFTag(pd, 5, 32)

	// VDS sector 33: Logical Volume Descriptor with Type 1 (partRef 0) + Type 2 Metadata (partRef 1)
	lvd := img[33*sector : 34*sector]
	binary.LittleEndian.PutUint32(lvd[212:216], sector)
	// FSD at partRef 1, block 0
	binary.LittleEndian.PutUint32(lvd[248:252], sector)
	binary.LittleEndian.PutUint32(lvd[252:256], 0)
	binary.LittleEndian.PutUint16(lvd[256:258], 1)

	var mapTable bytes.Buffer
	// Type 1 map (6 bytes)
	t1 := make([]byte, 6)
	t1[0] = 1
	t1[1] = 6
	binary.LittleEndian.PutUint16(t1[4:6], 0)
	mapTable.Write(t1)
	// Type 2 Metadata Partition map (64 bytes): metadata file EFE at phys block 0, backing phys part 0
	t2 := make([]byte, 64)
	t2[0] = 2
	t2[1] = 64
	copy(t2[5:], "*UDF Metadata Partition")
	binary.LittleEndian.PutUint16(t2[38:40], 0)
	binary.LittleEndian.PutUint32(t2[40:44], 0) // metadata file FE at phys block 0
	binary.LittleEndian.PutUint32(t2[44:48], 0xFFFFFFFF)
	mapTable.Write(t2)

	binary.LittleEndian.PutUint32(lvd[264:268], uint32(mapTable.Len()))
	binary.LittleEndian.PutUint32(lvd[268:272], 2)
	copy(lvd[440:], mapTable.Bytes())
	setUDFTag(lvd, 6, 33)

	// VDS sector 34: Terminating Descriptor
	setUDFTag(img[34*sector:35*sector], 8, 34)

	// Physical partition block 0 (sector 300): Metadata File EFE (maps metadata blocks 0..5 -> phys blocks 1..6)
	metaAD := make([]byte, 8)
	binary.LittleEndian.PutUint32(metaAD[0:4], 6*sector)
	binary.LittleEndian.PutUint32(metaAD[4:8], 1) // starts at phys block 1
	copy(img[partStart*sector:], makeEFE(250, 0, 6*sector, metaAD, 0))

	// Metadata block 0 (phys block 1): File Set Descriptor -> Root ICB at partRef 1, block 1
	fsd := img[(partStart+1)*sector : (partStart+2)*sector]
	binary.LittleEndian.PutUint32(fsd[400:404], sector)
	binary.LittleEndian.PutUint32(fsd[404:408], 1)
	binary.LittleEndian.PutUint16(fsd[408:410], 1)
	setUDFTag(fsd, 256, 0)

	// Metadata block 1 (phys block 2): Root directory EFE (inline FID for "BDMV" -> meta block 2)
	rootDirData := makeFID(encodeCS0ASCII("BDMV"), true, 2, 1)
	copy(img[(partStart+2)*sector:], makeEFE(4, 3, uint64(len(rootDirData)), rootDirData, 1))

	// Metadata block 2 (phys block 3): BDMV directory EFE (inline FIDs for "00001.m2ts" [ft=5] and "00002.m2ts" [ft=249 real-time])
	bdmvDirData := append(
		makeFID(encodeCS0UTF16BE("00001.m2ts"), false, 3, 1),
		makeFID(encodeCS0UTF16BE("00002.m2ts"), false, 4, 1)...,
	)
	copy(img[(partStart+3)*sector:], makeEFE(4, 3, uint64(len(bdmvDirData)), bdmvDirData, 2))

	// File payload stored across 2 non-contiguous physical extents:
	// Extent 1: phys block 20 (2048 bytes) = "PART1..."
	// Extent 2: phys block 25 (500 bytes)  = "PART2..."
	payload1 := bytes.Repeat([]byte("A"), 2048)
	payload2 := bytes.Repeat([]byte("B"), 500)
	copy(img[(partStart+20)*sector:], payload1)
	copy(img[(partStart+25)*sector:], payload2)

	// Metadata block 3 (phys block 4): File EFE using LongADs pointing into physical partition (partRef 0)
	fileADs := make([]byte, 32)
	binary.LittleEndian.PutUint32(fileADs[0:4], 2048)
	binary.LittleEndian.PutUint32(fileADs[4:8], 20)
	binary.LittleEndian.PutUint16(fileADs[8:10], 0)
	binary.LittleEndian.PutUint32(fileADs[16:20], 500)
	binary.LittleEndian.PutUint32(fileADs[20:24], 25)
	binary.LittleEndian.PutUint16(fileADs[24:26], 0)
	copy(img[(partStart+4)*sector:], makeEFE(5, 1, 2548, fileADs, 3))

	// Metadata block 4 (phys block 5): Real-Time File (FileType 249) EFE pointing to phys block 26
	rtPayload := bytes.Repeat([]byte("R"), 1024)
	copy(img[(partStart+26)*sector:], rtPayload)
	rtAD := make([]byte, 16)
	binary.LittleEndian.PutUint32(rtAD[0:4], uint32(len(rtPayload)))
	binary.LittleEndian.PutUint32(rtAD[4:8], 26)
	binary.LittleEndian.PutUint16(rtAD[8:10], 0)
	copy(img[(partStart+5)*sector:], makeEFE(249, 1, uint64(len(rtPayload)), rtAD, 4))

	ra := bytes.NewReader(img)
	parsed, err := Parse(ra, int64(len(img)))
	if err != nil {
		t.Fatalf("Parse UDF failed: %v", err)
	}
	entry, ok := parsed.FindFile("bdmv/00001.m2ts")
	if !ok || entry.Size != 2548 {
		t.Fatalf("expected BDMV/00001.m2ts size=2548, got ok=%v entry=%+v", ok, entry)
	}

	rs := OpenEntry(ra, entry)
	if _, err := rs.Seek(2040, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	cross := make([]byte, 20)
	n, err := io.ReadFull(rs, cross)
	if err != nil || n != 20 {
		t.Fatalf("cross-extent ReadFull failed: n=%d err=%v", n, err)
	}
	expected := append(bytes.Repeat([]byte("A"), 8), bytes.Repeat([]byte("B"), 12)...)
	if !bytes.Equal(cross, expected) {
		t.Fatalf("cross-extent mismatch: got %q want %q", cross, expected)
	}

	rtEntry, rtOK := parsed.FindFile("bdmv/00002.m2ts")
	if !rtOK || rtEntry.Size != int64(len(rtPayload)) {
		t.Fatalf("expected UDF real-time file BDMV/00002.m2ts size=%d, got ok=%v entry=%+v", len(rtPayload), rtOK, rtEntry)
	}
	rtGot, err := io.ReadAll(OpenEntry(ra, rtEntry))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(rtGot, rtPayload) {
		t.Fatalf("real-time file content mismatch")
	}
}

func TestParseISO9660JolietMultiExtent(t *testing.T) {
	const sector = 2048
	img := make([]byte, 40*sector)

	// PVD at sector 16 (plain ASCII)
	pvd := img[16*sector : 17*sector]
	pvd[0] = 1
	copy(pvd[1:6], "CD001")
	binary.LittleEndian.PutUint16(pvd[128:130], sector)

	// Joliet SVD at sector 17 (root dir at sector 20)
	svd := img[17*sector : 18*sector]
	svd[0] = 2
	copy(svd[1:6], "CD001")
	svd[88], svd[89], svd[90] = 0x25, 0x2F, 0x45
	binary.LittleEndian.PutUint16(svd[128:130], sector)
	rootRec := svd[156 : 156+34]
	rootRec[0] = 34
	binary.LittleEndian.PutUint32(rootRec[2:6], 20)
	binary.LittleEndian.PutUint32(rootRec[10:14], sector)
	rootRec[25] = 0x02

	// Terminator at sector 18
	img[18*sector] = 255
	copy(img[18*sector+1:], "CD001")

	encodeJolietName := func(s string) []byte {
		u := utf16.Encode([]rune(s))
		b := make([]byte, len(u)*2)
		for i, c := range u {
			binary.BigEndian.PutUint16(b[i*2:], c)
		}
		return b
	}
	appendISO9660Rec := func(dst []byte, extent, size uint32, flags byte, name []byte) []byte {
		recLen := 33 + len(name)
		if recLen%2 == 1 {
			recLen++
		}
		rec := make([]byte, recLen)
		rec[0] = byte(recLen)
		binary.LittleEndian.PutUint32(rec[2:6], extent)
		binary.LittleEndian.PutUint32(rec[10:14], size)
		rec[25] = flags
		rec[32] = byte(len(name))
		copy(rec[33:], name)
		return append(dst, rec...)
	}

	// Root dir at sector 20 -> VIDEO_TS dir at sector 21
	var rootBuf []byte
	rootBuf = appendISO9660Rec(rootBuf, 20, sector, 0x02, []byte{0x00})
	rootBuf = appendISO9660Rec(rootBuf, 20, sector, 0x02, []byte{0x01})
	rootBuf = appendISO9660Rec(rootBuf, 21, sector, 0x02, encodeJolietName("VIDEO_TS"))
	copy(img[20*sector:], rootBuf)

	// VIDEO_TS dir at sector 21 -> multi-extent VTS_01_1.VOB (extent 1 at sector 25 len 2048, extent 2 at sector 27 len 300)
	var vtsBuf []byte
	vobName := encodeJolietName("VTS_01_1.VOB;1")
	vtsBuf = appendISO9660Rec(vtsBuf, 25, 2048, 0x80, vobName)
	vtsBuf = appendISO9660Rec(vtsBuf, 27, 300, 0x00, vobName)
	copy(img[21*sector:], vtsBuf)

	copy(img[25*sector:], bytes.Repeat([]byte("X"), 2048))
	copy(img[27*sector:], bytes.Repeat([]byte("Y"), 300))

	ra := bytes.NewReader(img)
	parsed, err := Parse(ra, int64(len(img)))
	if err != nil {
		t.Fatalf("Parse ISO9660 failed: %v", err)
	}
	entry, ok := parsed.FindFile("VIDEO_TS/VTS_01_1.VOB")
	if !ok || entry.Size != 2348 {
		t.Fatalf("expected VIDEO_TS/VTS_01_1.VOB size=2348, got ok=%v entry=%+v", ok, entry)
	}
	got, err := io.ReadAll(OpenEntry(ra, entry))
	if err != nil {
		t.Fatal(err)
	}
	want := append(bytes.Repeat([]byte("X"), 2048), bytes.Repeat([]byte("Y"), 300)...)
	if !bytes.Equal(got, want) {
		t.Fatalf("multi-extent ISO9660 content mismatch")
	}
}

func TestParseRealMacOSHybridUDFImageIfAvailable(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("hdiutil is macOS-only")
	}
	if _, err := exec.LookPath("hdiutil"); err != nil {
		t.Skip("hdiutil not available")
	}

	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "disc")
	m2tsPath := filepath.Join(srcDir, "BDMV", "STREAM", "00001.m2ts")
	if err := os.MkdirAll(filepath.Dir(m2tsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	wantBytes := bytes.Repeat([]byte("M2TS-REAL-DISC-PAYLOAD-"), 512)
	if err := os.WriteFile(m2tsPath, wantBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	isoPath := filepath.Join(tmp, "test.iso")
	cmd := exec.Command("hdiutil", "makehybrid", "-udf", "-iso", "-joliet", "-o", isoPath, srcDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hdiutil makehybrid failed: %v (%s)", err, string(out))
	}

	f, err := os.Open(isoPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	st, _ := f.Stat()

	parsed, err := Parse(f, st.Size())
	if err != nil {
		t.Fatalf("Parse real hdiutil ISO failed: %v", err)
	}
	entry, ok := parsed.FindFile("BDMV/STREAM/00001.m2ts")
	if !ok {
		t.Fatalf("expected BDMV/STREAM/00001.m2ts in real ISO, got %+v", parsed.Files)
	}
	gotBytes, err := io.ReadAll(OpenEntry(f, entry))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBytes, wantBytes) {
		t.Fatalf("real ISO file content mismatch: got %d bytes want %d bytes", len(gotBytes), len(wantBytes))
	}
}
