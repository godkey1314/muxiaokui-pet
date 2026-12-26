//go:build windows

package envcheck

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	pdhFmtLarge uint32 = 0x00000400
	pdhMoreData uint32 = 0x800007D2

	gpuDedicatedUsageCounterPath    = `\GPU Adapter Memory(*)\Dedicated Usage`
	gpuProcessLocalUsageCounterPath = `\GPU Process Memory(*)\Local Usage`

	maxAdapterPDHBufferBytes uint32 = 4 * 1024 * 1024
	maxProcessPDHBufferBytes uint32 = 16 * 1024 * 1024
)

var (
	procGetSystemTimes           = kernel32DLL.NewProc("GetSystemTimes")
	pdhDLL                       = windows.NewLazySystemDLL("pdh.dll")
	procPdhOpenQueryW            = pdhDLL.NewProc("PdhOpenQueryW")
	procPdhCloseQuery            = pdhDLL.NewProc("PdhCloseQuery")
	procPdhAddEnglishCounterW    = pdhDLL.NewProc("PdhAddEnglishCounterW")
	procPdhCollectQueryData      = pdhDLL.NewProc("PdhCollectQueryData")
	procPdhGetFormattedCounterAr = pdhDLL.NewProc("PdhGetFormattedCounterArrayW")
)

type winFileTime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

func (ft winFileTime) uint64() uint64 {
	return (uint64(ft.HighDateTime) << 32) | uint64(ft.LowDateTime)
}

type pdhFmtCounterValueLarge struct {
	CStatus    uint32
	_          uint32
	LargeValue int64
}

type pdhFmtCounterValueItemW struct {
	Name     uintptr
	FmtValue pdhFmtCounterValueLarge
}

type platformMetricsState struct {
	initialized    bool
	pdhOK          bool
	query          uintptr
	counter        uintptr
	procCounter    uintptr
	hasProcCounter bool
}

func newPlatformMetricsState() *platformMetricsState {
	return &platformMetricsState{}
}

func (s *platformMetricsState) ensurePDH() bool {
	if s.initialized {
		return s.pdhOK
	}
	s.initialized = true

	if err := procPdhOpenQueryW.Find(); err != nil {
		return false
	}
	if err := procPdhAddEnglishCounterW.Find(); err != nil {
		return false
	}
	if err := procPdhCollectQueryData.Find(); err != nil {
		return false
	}
	if err := procPdhGetFormattedCounterAr.Find(); err != nil {
		return false
	}
	if err := procPdhCloseQuery.Find(); err != nil {
		return false
	}

	var q uintptr
	r1, _, _ := procPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&q)))
	if r1 != 0 || q == 0 {
		return false
	}

	pathPtr, err := windows.UTF16PtrFromString(gpuDedicatedUsageCounterPath)
	if err != nil {
		_, _, _ = procPdhCloseQuery.Call(q)
		return false
	}

	var c uintptr
	r2, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(pathPtr)), 0, uintptr(unsafe.Pointer(&c)))
	if r2 != 0 || c == 0 {
		_, _, _ = procPdhCloseQuery.Call(q)
		return false
	}

	s.query = q
	s.counter = c
	s.pdhOK = true

	// Attach per-process Local Usage counter on the same query. Failure degrades gracefully
	// without impacting adapter-level dedicated VRAM readings.
	if procPathPtr, err := windows.UTF16PtrFromString(gpuProcessLocalUsageCounterPath); err == nil {
		var pc uintptr
		r3, _, _ := procPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(procPathPtr)), 0, uintptr(unsafe.Pointer(&pc)))
		if r3 == 0 && pc != 0 {
			s.procCounter = pc
			s.hasProcCounter = true
		}
	}
	return true
}

// isPDHCounterValueValid reports whether a Windows PDH CStatus code represents a valid reading
// (PDH_CSTATUS_VALID_DATA = 0x0 or PDH_CSTATUS_NEW_DATA = 0x1).
func isPDHCounterValueValid(cStatus uint32) bool {
	return cStatus == 0 || cStatus == 1
}

// parseGPUProcessInstancePID extracts the positive process ID from a Windows PDH
// `\GPU Process Memory(*)\Local Usage` instance name such as
// `pid_35720_luid_0x00000000_0x0000fbc0_phys_0`.
func parseGPUProcessInstancePID(instanceName string) (int, bool) {
	if !strings.HasPrefix(instanceName, "pid_") {
		return 0, false
	}
	rest := instanceName[len("pid_"):]
	if idx := strings.IndexByte(rest, '_'); idx >= 0 {
		rest = rest[:idx]
	}
	if len(rest) == 0 {
		return 0, false
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return 0, false
		}
	}
	pid, err := strconv.Atoi(rest)
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func isLowerHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f')
}

// extractGPULUIDPrefix extracts and normalizes the `luid_0xHHHHHHHH_0xLLLLLLLL_` prefix
// from a Windows PDH GPU adapter or process counter instance name such as
// `luid_0x00000000_0x0000fbc0_phys_0` or `pid_10852_luid_0x00000000_0x0000fbc0_phys_0`.
func extractGPULUIDPrefix(instanceName string) (string, bool) {
	lower := strings.ToLower(instanceName)
	searchStart := 0
	idx := -1
	for {
		rel := strings.Index(lower[searchStart:], "luid_0x")
		if rel < 0 {
			return "", false
		}
		pos := searchStart + rel
		if pos == 0 || lower[pos-1] == '_' {
			idx = pos
			break
		}
		searchStart = pos + 1
	}

	rest := lower[idx+len("luid_0x"):]
	sep := strings.Index(rest, "_0x")
	if sep <= 0 || sep > 8 {
		return "", false
	}
	hiStr := rest[:sep]
	for i := 0; i < len(hiStr); i++ {
		if !isLowerHexDigit(hiStr[i]) {
			return "", false
		}
	}

	afterSep := rest[sep+len("_0x"):]
	loStr := afterSep
	if loEnd := strings.IndexByte(afterSep, '_'); loEnd >= 0 {
		loStr = afterSep[:loEnd]
	}
	if len(loStr) == 0 || len(loStr) > 8 {
		return "", false
	}
	for i := 0; i < len(loStr); i++ {
		if !isLowerHexDigit(loStr[i]) {
			return "", false
		}
	}

	hi, err1 := strconv.ParseUint(hiStr, 16, 32)
	lo, err2 := strconv.ParseUint(loStr, 16, 32)
	if err1 != nil || err2 != nil || (hi == 0 && lo == 0) {
		return "", false
	}
	return fmt.Sprintf("luid_0x%08x_0x%08x_", uint32(hi), uint32(lo)), true
}

type pdhCounterSample struct {
	name  string
	value uint64
}

func selectAdapterDedicatedVRAM(samples []pdhCounterSample, targetLUID string) (dedicatedBytes uint64, selectedLUID string, ok bool) {
	normalizedTarget := strings.ToLower(strings.TrimSpace(targetLUID))
	var (
		targetMatched bool
		targetVal     uint64
		fallbackOK    bool
		fallbackVal   uint64
		fallbackLUID  string
	)
	for _, sample := range samples {
		luid, hasLUID := extractGPULUIDPrefix(sample.name)
		if normalizedTarget != "" && hasLUID && luid == normalizedTarget {
			if !targetMatched || sample.value > targetVal {
				targetVal = sample.value
				targetMatched = true
			}
		}
		if !fallbackOK || sample.value > fallbackVal {
			fallbackVal = sample.value
			fallbackOK = true
			if hasLUID {
				fallbackLUID = luid
			} else {
				fallbackLUID = ""
			}
		}
	}
	if targetMatched {
		return targetVal, normalizedTarget, true
	}
	if fallbackOK {
		return fallbackVal, fallbackLUID, true
	}
	return 0, "", false
}

func aggregateProcessLocalVRAM(samples []pdhCounterSample, selectedLUID string) map[int]uint64 {
	normalizedLUID := strings.ToLower(strings.TrimSpace(selectedLUID))
	var out map[int]uint64
	for _, sample := range samples {
		if sample.value == 0 {
			continue
		}
		pid, pidOK := parseGPUProcessInstancePID(sample.name)
		if !pidOK {
			continue
		}
		if normalizedLUID != "" {
			luid, hasLUID := extractGPULUIDPrefix(sample.name)
			if !hasLUID || luid != normalizedLUID {
				continue
			}
		}
		if out == nil {
			out = make(map[int]uint64, 32)
		}
		out[pid] += sample.value
	}
	return out
}

func readPDHCounterArray(counter uintptr, maxBufBytes uint32) ([]byte, uint32, bool) {
	var bufSize uint32
	var itemCount uint32
	r1, _, _ := procPdhGetFormattedCounterAr.Call(
		counter,
		uintptr(pdhFmtLarge),
		uintptr(unsafe.Pointer(&bufSize)),
		uintptr(unsafe.Pointer(&itemCount)),
		0,
	)
	if uint32(r1) != pdhMoreData || bufSize == 0 || itemCount == 0 || bufSize > maxBufBytes {
		return nil, 0, false
	}

	itemSize := unsafe.Sizeof(pdhFmtCounterValueItemW{})
	if itemSize == 0 {
		return nil, 0, false
	}

	// Retry once if the active instance count grows between size query and data read.
	for attempt := 0; attempt < 2; attempt++ {
		if bufSize == 0 || bufSize > maxBufBytes {
			return nil, 0, false
		}
		buf := make([]byte, bufSize)
		r2, _, _ := procPdhGetFormattedCounterAr.Call(
			counter,
			uintptr(pdhFmtLarge),
			uintptr(unsafe.Pointer(&bufSize)),
			uintptr(unsafe.Pointer(&itemCount)),
			uintptr(unsafe.Pointer(&buf[0])),
		)
		if r2 == 0 {
			if itemCount == 0 || uintptr(itemCount) > uintptr(len(buf))/itemSize {
				return nil, 0, false
			}
			return buf, itemCount, true
		}
		if uint32(r2) != pdhMoreData {
			return nil, 0, false
		}
	}
	return nil, 0, false
}

func utf16StringInBuffer(ptr uintptr, buf []byte) (string, bool) {
	if ptr == 0 || len(buf) < 2 {
		return "", false
	}
	base := uintptr(unsafe.Pointer(&buf[0]))
	end := base + uintptr(len(buf))
	if ptr < base || ptr >= end {
		return "", false
	}
	offset := ptr - base
	if offset%2 != 0 {
		return "", false
	}
	maxUnits := int((end - ptr) / 2)
	if maxUnits <= 0 {
		return "", false
	}
	units := unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buf[0]), offset)), maxUnits)
	s := windows.UTF16ToString(units)
	runtime.KeepAlive(buf)
	return s, true
}

func (s *platformMetricsState) readGPUVRAMStats(targetLUID string) (adapterDedicatedBytes uint64, adapterOK bool, processLocalBytes map[int]uint64) {
	if !s.ensurePDH() {
		return 0, false, nil
	}
	// Single PdhCollectQueryData snapshots both adapter and per-process counters atomically.
	r1, _, _ := procPdhCollectQueryData.Call(s.query)
	if r1 != 0 {
		return 0, false, nil
	}

	itemSize := unsafe.Sizeof(pdhFmtCounterValueItemW{})
	var selectedLUID string

	if buf, itemCount, ok := readPDHCounterArray(s.counter, maxAdapterPDHBufferBytes); ok {
		adapterSamples := make([]pdhCounterSample, 0, itemCount)
		base := unsafe.Pointer(&buf[0])
		for i := uintptr(0); i < uintptr(itemCount); i++ {
			item := (*pdhFmtCounterValueItemW)(unsafe.Add(base, i*itemSize))
			if !isPDHCounterValueValid(item.FmtValue.CStatus) || item.FmtValue.LargeValue < 0 {
				continue
			}
			name, _ := utf16StringInBuffer(item.Name, buf)
			adapterSamples = append(adapterSamples, pdhCounterSample{
				name:  name,
				value: uint64(item.FmtValue.LargeValue),
			})
		}
		runtime.KeepAlive(buf)
		adapterDedicatedBytes, selectedLUID, adapterOK = selectAdapterDedicatedVRAM(adapterSamples, targetLUID)
	}

	if s.hasProcCounter && s.procCounter != 0 {
		if procBuf, procCount, ok := readPDHCounterArray(s.procCounter, maxProcessPDHBufferBytes); ok {
			procSamples := make([]pdhCounterSample, 0, procCount)
			base := unsafe.Pointer(&procBuf[0])
			for i := uintptr(0); i < uintptr(procCount); i++ {
				item := (*pdhFmtCounterValueItemW)(unsafe.Add(base, i*itemSize))
				if !isPDHCounterValueValid(item.FmtValue.CStatus) || item.FmtValue.LargeValue <= 0 {
					continue
				}
				name, nameOK := utf16StringInBuffer(item.Name, procBuf)
				if !nameOK {
					continue
				}
				procSamples = append(procSamples, pdhCounterSample{
					name:  name,
					value: uint64(item.FmtValue.LargeValue),
				})
			}
			runtime.KeepAlive(procBuf)
			processLocalBytes = aggregateProcessLocalVRAM(procSamples, selectedLUID)
		}
	}

	return adapterDedicatedBytes, adapterOK, processLocalBytes
}

func (s *platformMetricsState) close() {
	if s.query != 0 {
		_, _, _ = procPdhCloseQuery.Call(s.query)
		s.query = 0
		s.counter = 0
		s.procCounter = 0
	}
	s.hasProcCounter = false
	s.pdhOK = false
}

func readLiveRAMStats() (usedGB float64, totalGB float64, percent float64, ok bool) {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r1 == 0 || ms.TotalPhys == 0 {
		return 0, 0, 0, false
	}
	var usedBytes uint64
	if ms.TotalPhys >= ms.AvailPhys {
		usedBytes = ms.TotalPhys - ms.AvailPhys
	}
	const gb = 1024 * 1024 * 1024
	usedGB = float64(usedBytes) / gb
	totalGB = float64(ms.TotalPhys) / gb
	percent = (float64(usedBytes) / float64(ms.TotalPhys)) * 100
	return usedGB, totalGB, percent, true
}

func readSystemCPUTimes() (idle, kernel, user uint64, ok bool) {
	var idleFT, kernelFT, userFT winFileTime
	r1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&idleFT)),
		uintptr(unsafe.Pointer(&kernelFT)),
		uintptr(unsafe.Pointer(&userFT)),
	)
	if r1 == 0 {
		return 0, 0, 0, false
	}
	return idleFT.uint64(), kernelFT.uint64(), userFT.uint64(), true
}
