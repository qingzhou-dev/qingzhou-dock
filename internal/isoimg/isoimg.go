package isoimg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
)

const defaultSectorSize int64 = 2048

var (
	// ErrInvalidISO indicates the image is neither a valid UDF nor ISO9660 filesystem.
	ErrInvalidISO = errors.New("无法识别的 ISO 镜像格式（非 UDF / ISO9660）")
	// ErrEntryNotFound indicates the requested path does not exist inside the ISO image.
	ErrEntryNotFound = errors.New("ISO 镜像中未找到指定文件")
)

// Extent represents a contiguous byte range inside the underlying ISO image (or a sparse zero run).
type Extent struct {
	Offset int64
	Length int64
	Sparse bool
}

// FileEntry describes a regular file inside the ISO image and its physical byte extents.
type FileEntry struct {
	RelPath string
	Size    int64
	Extents []Extent
}

// DiscImage holds the flattened list of regular files discovered inside an ISO image.
type DiscImage struct {
	Files       []FileEntry
	byExactPath map[string]int
	byLowerPath map[string]int
}

// Parse reads the directory tree of a UDF (1.02–2.60) or ISO9660/Joliet disc image.
// UDF is preferred when present because Blu-ray and >4 GiB DVD images rely on UDF.
func Parse(ra io.ReaderAt, size int64) (*DiscImage, error) {
	if ra == nil || size < 17*defaultSectorSize {
		return nil, ErrInvalidISO
	}

	var files []FileEntry
	if udfFiles, err := parseUDF(ra, size); err == nil && len(udfFiles) > 0 {
		files = udfFiles
	} else if isoFiles, isoErr := parseISO9660(ra, size); isoErr == nil && len(isoFiles) > 0 {
		files = isoFiles
	} else {
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidISO, err)
		}
		return nil, ErrInvalidISO
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].RelPath < files[j].RelPath
	})

	img := &DiscImage{
		Files:       files,
		byExactPath: make(map[string]int, len(files)),
		byLowerPath: make(map[string]int, len(files)),
	}
	for i, f := range files {
		img.byExactPath[f.RelPath] = i
		img.byLowerPath[strings.ToLower(f.RelPath)] = i
	}
	return img, nil
}

// FindFile locates a regular file by relative path (case-sensitive first, then case-insensitive).
func (d *DiscImage) FindFile(relPath string) (*FileEntry, bool) {
	if d == nil {
		return nil, false
	}
	clean := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(relPath, "\\", "/")), "/")
	if idx, ok := d.byExactPath[clean]; ok {
		return &d.Files[idx], true
	}
	if idx, ok := d.byLowerPath[strings.ToLower(clean)]; ok {
		return &d.Files[idx], true
	}
	return nil, false
}

// ReaderAtFromReadSeeker returns rs as an io.ReaderAt directly if supported,
// or wraps it with mutex-synchronized Seek+ReadAt fallback.
func ReaderAtFromReadSeeker(rs io.ReadSeeker) io.ReaderAt {
	if ra, ok := rs.(io.ReaderAt); ok {
		return ra
	}
	return &readSeekerReaderAt{rs: rs}
}

type readSeekerReaderAt struct {
	mu sync.Mutex
	rs io.ReadSeeker
}

func (r *readSeekerReaderAt) ReadAt(p []byte, off int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.rs.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.rs, p)
}

// OpenEntry returns an io.ReadSeeker backed by ra for the file's extents.
func OpenEntry(ra io.ReaderAt, entry *FileEntry) io.ReadSeeker {
	return &extentReadSeeker{
		ra:      ra,
		extents: entry.Extents,
		size:    entry.Size,
	}
}

type extentReadSeeker struct {
	ra      io.ReaderAt
	extents []Extent
	size    int64
	pos     int64
}

func (e *extentReadSeeker) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = e.pos + offset
	case io.SeekEnd:
		next = e.size + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if next < 0 {
		return 0, errors.New("negative position")
	}
	e.pos = next
	return next, nil
}

func (e *extentReadSeeker) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if e.pos >= e.size {
		return 0, io.EOF
	}
	remain := e.size - e.pos
	if int64(len(p)) > remain {
		p = p[:remain]
	}

	var logicalCursor int64
	for _, ext := range e.extents {
		extEnd := logicalCursor + ext.Length
		if e.pos < extEnd {
			inExtOffset := e.pos - logicalCursor
			toRead := ext.Length - inExtOffset
			if int64(len(p)) < toRead {
				toRead = int64(len(p))
			}
			if ext.Sparse {
				clear(p[:toRead])
				e.pos += toRead
				return int(toRead), nil
			}
			n, err := e.ra.ReadAt(p[:toRead], ext.Offset+inExtOffset)
			e.pos += int64(n)
			return n, err
		}
		logicalCursor = extEnd
	}
	return 0, io.EOF
}

func appendMergedExtent(extents []Extent, next Extent) []Extent {
	if next.Length <= 0 {
		return extents
	}
	if len(extents) > 0 {
		last := &extents[len(extents)-1]
		if !last.Sparse && !next.Sparse && last.Offset+last.Length == next.Offset {
			last.Length += next.Length
			return extents
		}
		if last.Sparse && next.Sparse {
			last.Length += next.Length
			return extents
		}
	}
	return append(extents, next)
}

func sliceExtents(extents []Extent, byteOffset, byteLen int64) ([]Extent, error) {
	if byteLen == 0 {
		return nil, nil
	}
	var out []Extent
	var cursor int64
	targetEnd := byteOffset + byteLen
	for _, ext := range extents {
		extEnd := cursor + ext.Length
		if extEnd <= byteOffset {
			cursor = extEnd
			continue
		}
		if cursor >= targetEnd {
			break
		}
		startInExt := int64(0)
		if byteOffset > cursor {
			startInExt = byteOffset - cursor
		}
		endInExt := ext.Length
		if targetEnd < extEnd {
			endInExt = targetEnd - cursor
		}
		segLen := endInExt - startInExt
		if segLen > 0 {
			out = appendMergedExtent(out, Extent{
				Offset: ext.Offset + startInExt,
				Length: segLen,
				Sparse: ext.Sparse,
			})
		}
		cursor = extEnd
	}
	var got int64
	for _, x := range out {
		got += x.Length
	}
	if got < byteLen {
		return nil, fmt.Errorf("extent out of bounds: want %d got %d", byteLen, got)
	}
	return out, nil
}

// --- UDF (ECMA-167 / OSTA UDF 1.02 - 2.60) ---

type udfLongAD struct {
	length   uint32
	block    uint32
	partRef  uint16
}

type udfPartitionMap struct {
	isMetadata  bool
	physPartNum uint16
	metaExtents []Extent
}

type udfContext struct {
	ra             io.ReaderAt
	size           int64
	blockSize      int64
	physPartitions map[uint16]int64 // physical partition number -> start byte offset
	partMaps       []udfPartitionMap
}

func parseUDFTag(buf []byte) (uint16, bool) {
	if len(buf) < 16 {
		return 0, false
	}
	var sum uint8
	for i := 0; i < 16; i++ {
		if i != 4 {
			sum += buf[i]
		}
	}
	if sum != buf[4] {
		return 0, false
	}
	return binary.LittleEndian.Uint16(buf[0:2]), true
}

func parseLongAD(buf []byte) udfLongAD {
	return udfLongAD{
		length:  binary.LittleEndian.Uint32(buf[0:4]),
		block:   binary.LittleEndian.Uint32(buf[4:8]),
		partRef: binary.LittleEndian.Uint16(buf[8:10]),
	}
}

func parseUDF(ra io.ReaderAt, size int64) ([]FileEntry, error) {
	sectorSize := defaultSectorSize
	avdp := make([]byte, sectorSize)
	anchorSectors := []int64{256}
	if totalSec := size / sectorSize; totalSec > 256 {
		anchorSectors = append(anchorSectors, totalSec-256, totalSec-1)
	}

	foundAnchor := false
	for _, sec := range anchorSectors {
		if _, err := ra.ReadAt(avdp, sec*sectorSize); err != nil {
			continue
		}
		if tag, ok := parseUDFTag(avdp); ok && tag == 2 {
			foundAnchor = true
			break
		}
	}
	if !foundAnchor {
		return nil, errors.New("missing UDF AVDP")
	}

	vdsCandidates := [][2]uint32{
		{binary.LittleEndian.Uint32(avdp[16:20]), binary.LittleEndian.Uint32(avdp[20:24])}, // main VDS
		{binary.LittleEndian.Uint32(avdp[24:28]), binary.LittleEndian.Uint32(avdp[28:32])}, // reserve VDS
	}

	uctx := &udfContext{
		ra:             ra,
		size:           size,
		blockSize:      sectorSize,
		physPartitions: make(map[uint16]int64),
	}

	var fsdAD udfLongAD
	var rawMapTable []byte
	var numPartMaps uint32
	foundLVD := false

	for _, cand := range vdsCandidates {
		vdsLen := int64(cand[0])
		vdsStart := int64(cand[1]) * sectorSize
		if vdsLen == 0 || vdsStart <= 0 || vdsStart+vdsLen > size {
			continue
		}
		vdsBuf := make([]byte, vdsLen)
		if _, err := ra.ReadAt(vdsBuf, vdsStart); err != nil {
			continue
		}
		for off := int64(0); off+512 <= vdsLen; off += sectorSize {
			sec := vdsBuf[off:]
			tag, ok := parseUDFTag(sec)
			if !ok || tag == 8 || tag == 0 {
				break
			}
			switch tag {
			case 5: // Partition Descriptor
				partNum := binary.LittleEndian.Uint16(sec[22:24])
				partStartSec := binary.LittleEndian.Uint32(sec[188:192])
				uctx.physPartitions[partNum] = int64(partStartSec) * sectorSize
			case 6: // Logical Volume Descriptor
				if bs := binary.LittleEndian.Uint32(sec[212:216]); bs >= 512 && bs <= 65536 {
					uctx.blockSize = int64(bs)
				}
				fsdAD = parseLongAD(sec[248:264])
				mapLen := binary.LittleEndian.Uint32(sec[264:268])
				numPartMaps = binary.LittleEndian.Uint32(sec[268:272])
				if int64(440)+int64(mapLen) <= int64(len(sec)) {
					rawMapTable = append([]byte(nil), sec[440:440+mapLen]...)
				}
				foundLVD = true
			}
		}
		if foundLVD && len(uctx.physPartitions) > 0 {
			break
		}
	}
	if !foundLVD || len(uctx.physPartitions) == 0 {
		return nil, errors.New("incomplete UDF volume descriptors")
	}

	if err := uctx.parsePartitionMaps(rawMapTable, numPartMaps); err != nil {
		return nil, err
	}

	fsdBytes, err := uctx.readBlocks(fsdAD.partRef, fsdAD.block, int64(fsdAD.length&0x3FFFFFFF))
	if err != nil {
		return nil, fmt.Errorf("read UDF FSD: %w", err)
	}
	if tag, ok := parseUDFTag(fsdBytes); !ok || tag != 256 || len(fsdBytes) < 416 {
		return nil, errors.New("invalid UDF File Set Descriptor")
	}
	rootICB := parseLongAD(fsdBytes[400:416])

	visited := make(map[string]bool)
	var out []FileEntry
	if err := uctx.walkDir("", rootICB, visited, 0, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (u *udfContext) parsePartitionMaps(raw []byte, expected uint32) error {
	var rawEntries [][]byte
	off := 0
	for i := uint32(0); i < expected && off+2 <= len(raw); i++ {
		mapType := raw[off]
		mapLen := int(raw[off+1])
		if mapLen < 2 || off+mapLen > len(raw) {
			break
		}
		_ = mapType
		rawEntries = append(rawEntries, raw[off:off+mapLen])
		off += mapLen
	}

	u.partMaps = make([]udfPartitionMap, len(rawEntries))
	// Pass 1: resolve Type 1 physical partition maps.
	for i, entry := range rawEntries {
		if entry[0] == 1 && len(entry) >= 6 {
			u.partMaps[i] = udfPartitionMap{
				isMetadata:  false,
				physPartNum: binary.LittleEndian.Uint16(entry[4:6]),
			}
		}
	}
	// Pass 2: resolve Type 2 metadata/virtual/sparable partition maps.
	for i, entry := range rawEntries {
		if entry[0] != 2 {
			continue
		}
		if len(entry) >= 64 && bytes.Contains(entry[4:36], []byte("*UDF Metadata Partition")) {
			backingPart := binary.LittleEndian.Uint16(entry[38:40])
			metaFileLoc := binary.LittleEndian.Uint32(entry[40:44])
			metaMirrorLoc := binary.LittleEndian.Uint32(entry[44:48])

			extents, err := u.loadMetadataFileExtents(backingPart, metaFileLoc)
			if err != nil && metaMirrorLoc != 0xFFFFFFFF && metaMirrorLoc != metaFileLoc {
				extents, err = u.loadMetadataFileExtents(backingPart, metaMirrorLoc)
			}
			if err != nil {
				return fmt.Errorf("load UDF metadata partition: %w", err)
			}
			u.partMaps[i] = udfPartitionMap{
				isMetadata:  true,
				physPartNum: backingPart,
				metaExtents: extents,
			}
		} else if len(entry) >= 40 {
			u.partMaps[i] = udfPartitionMap{
				isMetadata:  false,
				physPartNum: binary.LittleEndian.Uint16(entry[38:40]),
			}
		}
	}
	if len(u.partMaps) == 0 {
		// Fallback: map partRef 0 to first discovered physical partition.
		for phys := range u.physPartitions {
			u.partMaps = append(u.partMaps, udfPartitionMap{physPartNum: phys})
			break
		}
	}
	return nil
}

func (u *udfContext) loadMetadataFileExtents(backingPhysPart uint16, block uint32) ([]Extent, error) {
	physStart, ok := u.physPartitions[backingPhysPart]
	if !ok {
		return nil, fmt.Errorf("missing backing partition %d", backingPhysPart)
	}
	buf := make([]byte, u.blockSize)
	if _, err := u.ra.ReadAt(buf, physStart+int64(block)*u.blockSize); err != nil {
		return nil, err
	}
	// Temporarily resolve via a synthetic physical partition ref matching backingPhysPart.
	_, extents, _, _, err := u.parseFileEntryBuf(buf, backingPhysPart, true)
	return extents, err
}

func (u *udfContext) resolveBlockRange(partRef uint16, block uint32, byteLen int64, isPhysical bool) ([]Extent, error) {
	if byteLen == 0 {
		return nil, nil
	}
	if isPhysical {
		physStart, ok := u.physPartitions[partRef]
		if !ok {
			return nil, fmt.Errorf("unknown physical partition %d", partRef)
		}
		off := physStart + int64(block)*u.blockSize
		if off+byteLen > u.size {
			return nil, fmt.Errorf("physical extent out of image bounds")
		}
		return []Extent{{Offset: off, Length: byteLen}}, nil
	}
	if int(partRef) >= len(u.partMaps) {
		return nil, fmt.Errorf("invalid partition ref %d", partRef)
	}
	pm := u.partMaps[partRef]
	if !pm.isMetadata {
		physStart, ok := u.physPartitions[pm.physPartNum]
		if !ok {
			return nil, fmt.Errorf("unknown physical partition %d", pm.physPartNum)
		}
		off := physStart + int64(block)*u.blockSize
		if off+byteLen > u.size {
			return nil, fmt.Errorf("partition extent out of image bounds")
		}
		return []Extent{{Offset: off, Length: byteLen}}, nil
	}
	return sliceExtents(pm.metaExtents, int64(block)*u.blockSize, byteLen)
}

func (u *udfContext) readBlocks(partRef uint16, block uint32, byteLen int64) ([]byte, error) {
	exts, err := u.resolveBlockRange(partRef, block, byteLen, false)
	if err != nil {
		return nil, err
	}
	return readExtents(u.ra, exts, byteLen)
}

func readExtents(ra io.ReaderAt, exts []Extent, totalLen int64) ([]byte, error) {
	buf := make([]byte, totalLen)
	var written int64
	for _, ext := range exts {
		if written >= totalLen {
			break
		}
		n := ext.Length
		if written+n > totalLen {
			n = totalLen - written
		}
		if !ext.Sparse {
			if _, err := ra.ReadAt(buf[written:written+n], ext.Offset); err != nil {
				return nil, err
			}
		}
		written += n
	}
	return buf, nil
}

func (u *udfContext) parseFileEntryAt(icb udfLongAD) (fileType uint8, extents []Extent, inlineData []byte, infoLen int64, err error) {
	buf, err := u.readBlocks(icb.partRef, icb.block, u.blockSize)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	return u.parseFileEntryBuf(buf, icb.partRef, false)
}

func (u *udfContext) parseFileEntryBuf(buf []byte, defaultPart uint16, isPhysical bool) (fileType uint8, extents []Extent, inlineData []byte, infoLen int64, err error) {
	tag, ok := parseUDFTag(buf)
	if !ok || (tag != 261 && tag != 266) {
		return 0, nil, nil, 0, fmt.Errorf("unexpected file entry tag %d", tag)
	}
	fileType = buf[27]
	icbFlags := binary.LittleEndian.Uint16(buf[34:36])
	adType := icbFlags & 0x07
	infoLen = int64(binary.LittleEndian.Uint64(buf[56:64]))

	var adHeaderOffset int
	if tag == 261 {
		adHeaderOffset = 168
	} else {
		adHeaderOffset = 208
	}
	if len(buf) < adHeaderOffset+8 {
		return 0, nil, nil, 0, errors.New("truncated file entry")
	}
	lEA := int(binary.LittleEndian.Uint32(buf[adHeaderOffset : adHeaderOffset+4]))
	lAD := int(binary.LittleEndian.Uint32(buf[adHeaderOffset+4 : adHeaderOffset+8]))
	adStart := adHeaderOffset + 8 + lEA
	if adStart+lAD > len(buf) {
		return 0, nil, nil, 0, errors.New("file entry allocation descriptors out of bounds")
	}
	adBytes := buf[adStart : adStart+lAD]

	if adType == 3 {
		if int64(len(adBytes)) > infoLen {
			adBytes = adBytes[:infoLen]
		}
		return fileType, nil, adBytes, infoLen, nil
	}

	extents, err = u.collectADExtents(adType, defaultPart, isPhysical, adBytes, infoLen, 0)
	if err != nil {
		return 0, nil, nil, 0, err
	}
	return fileType, extents, nil, infoLen, nil
}

func (u *udfContext) collectADExtents(adType uint16, defaultPart uint16, isPhysical bool, adBytes []byte, infoLen int64, depth int) ([]Extent, error) {
	if depth > 64 {
		return nil, errors.New("allocation extent chain too deep")
	}
	var step int
	switch adType {
	case 0:
		step = 8
	case 1:
		step = 16
	case 2:
		step = 20
	default:
		return nil, fmt.Errorf("unsupported AD type %d", adType)
	}

	var out []Extent
	var accumulated int64

	for off := 0; off+step <= len(adBytes); off += step {
		rawLen := binary.LittleEndian.Uint32(adBytes[off : off+4])
		extType := rawLen >> 30
		byteLen := int64(rawLen & 0x3FFFFFFF)
		if byteLen == 0 {
			continue
		}

		var block uint32
		partRef := defaultPart
		switch adType {
		case 0:
			block = binary.LittleEndian.Uint32(adBytes[off+4 : off+8])
		case 1:
			block = binary.LittleEndian.Uint32(adBytes[off+4 : off+8])
			partRef = binary.LittleEndian.Uint16(adBytes[off+8 : off+10])
		case 2:
			block = binary.LittleEndian.Uint32(adBytes[off+12 : off+16])
			partRef = binary.LittleEndian.Uint16(adBytes[off+16 : off+18])
		}

		if extType == 3 {
			// Continuation Allocation Extent Descriptor (Tag 258)
			nextExts, err := u.resolveBlockRange(partRef, block, byteLen, isPhysical)
			if err != nil {
				return nil, err
			}
			aedBuf, err := readExtents(u.ra, nextExts, byteLen)
			if err != nil {
				return nil, err
			}
			if tag, ok := parseUDFTag(aedBuf); !ok || tag != 258 || len(aedBuf) < 24 {
				return nil, errors.New("invalid allocation extent descriptor")
			}
			nextLAD := int(binary.LittleEndian.Uint32(aedBuf[20:24]))
			if 24+nextLAD > len(aedBuf) {
				return nil, errors.New("truncated allocation extent descriptor")
			}
			more, err := u.collectADExtents(adType, defaultPart, isPhysical, aedBuf[24:24+nextLAD], infoLen-accumulated, depth+1)
			if err != nil {
				return nil, err
			}
			for _, m := range more {
				out = appendMergedExtent(out, m)
				accumulated += m.Length
			}
			break
		}

		if infoLen > 0 && accumulated+byteLen > infoLen {
			byteLen = infoLen - accumulated
		}
		if byteLen <= 0 {
			break
		}

		if extType == 1 || extType == 2 {
			out = appendMergedExtent(out, Extent{Length: byteLen, Sparse: true})
			accumulated += byteLen
			continue
		}

		resolved, err := u.resolveBlockRange(partRef, block, byteLen, isPhysical)
		if err != nil {
			return nil, err
		}
		for _, r := range resolved {
			out = appendMergedExtent(out, r)
		}
		accumulated += byteLen
		if infoLen > 0 && accumulated >= infoLen {
			break
		}
	}
	return out, nil
}

func (u *udfContext) walkDir(dirPath string, icb udfLongAD, visited map[string]bool, depth int, out *[]FileEntry) error {
	if depth > 32 {
		return nil
	}
	visitKey := fmt.Sprintf("%d:%d", icb.partRef, icb.block)
	if visited[visitKey] {
		return nil
	}
	visited[visitKey] = true

	fileType, extents, inlineData, infoLen, err := u.parseFileEntryAt(icb)
	if err != nil || fileType != 4 {
		return err
	}

	var dirBytes []byte
	if inlineData != nil {
		dirBytes = inlineData
	} else {
		const maxDirBytes = 32 * 1024 * 1024
		if infoLen > maxDirBytes {
			return errors.New("UDF directory too large")
		}
		dirBytes, err = readExtents(u.ra, extents, infoLen)
		if err != nil {
			return err
		}
	}

	for off := 0; off+38 <= len(dirBytes); {
		tag, ok := parseUDFTag(dirBytes[off:])
		if !ok || tag != 257 {
			break
		}
		chars := dirBytes[off+18]
		lFI := int(dirBytes[off+19])
		childICB := parseLongAD(dirBytes[off+20 : off+36])
		lIU := int(binary.LittleEndian.Uint16(dirBytes[off+36 : off+38]))

		totalLen := ((38 + lIU + lFI + 3) / 4) * 4
		if totalLen <= 0 || off+totalLen > len(dirBytes) {
			break
		}

		nameStart := off + 38 + lIU
		nameBytes := dirBytes[nameStart : nameStart+lFI]
		off += totalLen

		// Skip deleted (0x04) and parent ".." (0x08) entries.
		if chars&0x04 != 0 || chars&0x08 != 0 {
			continue
		}
		name := decodeUDFCompressedUnicode(nameBytes)
		if name == "" || name == "." || name == ".." {
			continue
		}

		childRel := name
		if dirPath != "" {
			childRel = dirPath + "/" + name
		}

		if chars&0x02 != 0 {
			if err := u.walkDir(childRel, childICB, visited, depth+1, out); err != nil {
				return err
			}
			continue
		}

		ft, fExtents, fInline, fSize, fErr := u.parseFileEntryAt(childICB)
		if fErr != nil || (ft != 5 && ft != 249) {
			// Skip symlinks, metadata streams, or unreadable special entries.
			// Accept FileType 5 (byte sequence) and 249 (OSTA UDF real-time A/V stream).
			continue
		}
		if fInline != nil {
			// Tiny inline files cannot be served via ReaderAt offset directly, skip unless zero size.
			continue
		}
		*out = append(*out, FileEntry{
			RelPath: childRel,
			Size:    fSize,
			Extents: fExtents,
		})
	}
	return nil
}

func decodeUDFCompressedUnicode(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	switch b[0] {
	case 8:
		runes := make([]rune, len(b)-1)
		for i, c := range b[1:] {
			runes[i] = rune(c)
		}
		return string(runes)
	case 16:
		return decodeUTF16BE(b[1:])
	default:
		return string(b)
	}
}

func decodeUTF16BE(b []byte) string {
	if len(b) < 2 {
		return ""
	}
	n := len(b) / 2
	u16 := make([]uint16, n)
	for i := 0; i < n; i++ {
		u16[i] = binary.BigEndian.Uint16(b[i*2 : i*2+2])
	}
	return string(utf16.Decode(u16))
}

// --- ISO9660 / Joliet (ECMA-119) ---

func parseISO9660(ra io.ReaderAt, size int64) ([]FileEntry, error) {
	var pvd []byte
	var joliet []byte
	sec := make([]byte, defaultSectorSize)

	for s := int64(16); s < 48 && (s+1)*defaultSectorSize <= size; s++ {
		if _, err := ra.ReadAt(sec, s*defaultSectorSize); err != nil {
			break
		}
		if string(sec[1:6]) != "CD001" {
			continue
		}
		vdType := sec[0]
		if vdType == 255 {
			break
		}
		if vdType == 1 && pvd == nil {
			pvd = append([]byte(nil), sec...)
		} else if vdType == 2 && isJolietEscape(sec[88:91]) && joliet == nil {
			joliet = append([]byte(nil), sec...)
		}
	}

	chosen := joliet
	isUTF16 := joliet != nil
	if chosen == nil {
		chosen = pvd
	}
	if chosen == nil {
		return nil, errors.New("missing ISO9660 volume descriptor")
	}

	blockSize := int64(binary.LittleEndian.Uint16(chosen[128:130]))
	if blockSize < 512 || blockSize > 65536 {
		blockSize = defaultSectorSize
	}

	rootRec := chosen[156 : 156+34]
	rootExtent := int64(binary.LittleEndian.Uint32(rootRec[2:6]))
	rootLen := int64(binary.LittleEndian.Uint32(rootRec[10:14]))

	visited := make(map[int64]bool)
	var out []FileEntry
	if err := walkISO9660Dir(ra, size, blockSize, "", rootExtent, rootLen, isUTF16, visited, 0, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func isJolietEscape(esc []byte) bool {
	return len(esc) >= 3 && esc[0] == 0x25 && esc[1] == 0x2F && (esc[2] == 0x40 || esc[2] == 0x43 || esc[2] == 0x45)
}

func walkISO9660Dir(
	ra io.ReaderAt,
	imageSize, blockSize int64,
	dirPath string,
	dirBlock, dirLen int64,
	isUTF16 bool,
	visited map[int64]bool,
	depth int,
	out *[]FileEntry,
) error {
	if depth > 32 || dirLen <= 0 {
		return nil
	}
	if visited[dirBlock] {
		return nil
	}
	visited[dirBlock] = true

	const maxDirBytes = 16 * 1024 * 1024
	if dirLen > maxDirBytes {
		return errors.New("ISO9660 directory too large")
	}
	dirOffset := dirBlock * blockSize
	if dirOffset+dirLen > imageSize {
		return errors.New("ISO9660 directory out of bounds")
	}

	buf := make([]byte, dirLen)
	if _, err := ra.ReadAt(buf, dirOffset); err != nil {
		return err
	}

	var pendingFile *FileEntry

	flushPending := func() {
		if pendingFile != nil {
			*out = append(*out, *pendingFile)
			pendingFile = nil
		}
	}

	for off := int64(0); off < dirLen; {
		recLen := int64(buf[off])
		if recLen == 0 {
			// Advance to next sector boundary.
			nextSec := ((off / defaultSectorSize) + 1) * defaultSectorSize
			if nextSec <= off {
				break
			}
			off = nextSec
			continue
		}
		if off+recLen > dirLen || recLen < 34 {
			break
		}
		rec := buf[off : off+recLen]
		off += recLen

		extentBlock := int64(binary.LittleEndian.Uint32(rec[2:6]))
		dataLen := int64(binary.LittleEndian.Uint32(rec[10:14]))
		flags := rec[25]
		idLen := int(rec[32])
		if 33+idLen > len(rec) || idLen == 0 {
			continue
		}
		rawID := rec[33 : 33+idLen]
		if idLen == 1 && (rawID[0] == 0x00 || rawID[0] == 0x01) {
			continue
		}

		var name string
		if isUTF16 {
			name = decodeUTF16BE(rawID)
		} else {
			name = string(rawID)
		}
		if semi := strings.IndexByte(name, ';'); semi >= 0 {
			name = name[:semi]
		}
		name = strings.TrimSuffix(name, ".")
		if name == "" {
			continue
		}

		rel := name
		if dirPath != "" {
			rel = dirPath + "/" + name
		}

		if flags&0x02 != 0 {
			flushPending()
			if err := walkISO9660Dir(ra, imageSize, blockSize, rel, extentBlock, dataLen, isUTF16, visited, depth+1, out); err != nil {
				return err
			}
			continue
		}

		byteOff := extentBlock * blockSize
		if byteOff+dataLen > imageSize {
			continue
		}
		ext := Extent{Offset: byteOff, Length: dataLen}
		if pendingFile != nil && pendingFile.RelPath == rel {
			pendingFile.Size += dataLen
			pendingFile.Extents = appendMergedExtent(pendingFile.Extents, ext)
		} else {
			flushPending()
			pendingFile = &FileEntry{
				RelPath: rel,
				Size:    dataLen,
				Extents: []Extent{ext},
			}
		}
		if flags&0x80 == 0 {
			flushPending()
		}
	}
	flushPending()
	return nil
}
