//go:build windows

package envcheck

import (
	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"muxiaokui-companion/internal/protocol"
)

const (
	winCPUKeyPath = `HARDWARE\DESCRIPTION\System\CentralProcessor\0`

	dxgiErrorNotFound       uint32 = 0x887A0002
	dxgiAdapterFlagRemote   uint32 = 0x1
	dxgiAdapterFlagSoftware uint32 = 0x2
	dxgiVendorMicrosoft     uint32 = 0x1414
	maxDXGIAdapters                = 64
)

var (
	kernel32DLL              = windows.NewLazySystemDLL("kernel32.dll")
	procGlobalMemoryStatusEx = kernel32DLL.NewProc("GlobalMemoryStatusEx")

	dxgiDLL                = windows.NewLazySystemDLL("dxgi.dll")
	procCreateDXGIFactory1 = dxgiDLL.NewProc("CreateDXGIFactory1")

	// IID_IDXGIFactory1 = {770aae78-f26f-4dba-a829-253c83d1b387}
	iidIDXGIFactory1 = windows.GUID{
		Data1: 0x770aae78,
		Data2: 0xf26f,
		Data3: 0x4dba,
		Data4: [8]byte{0xa8, 0x29, 0x25, 0x3c, 0x83, 0xd1, 0xb3, 0x87},
	}
)

type memoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type dxgiFactory1 struct {
	vtbl *dxgiFactory1Vtbl
}

type dxgiFactory1Vtbl struct {
	QueryInterface        uintptr
	AddRef                uintptr
	Release               uintptr
	SetPrivateData        uintptr
	SetPrivateDataIntf    uintptr
	GetPrivateData        uintptr
	GetParent             uintptr
	EnumAdapters          uintptr
	MakeWindowAssociation uintptr
	GetWindowAssociation  uintptr
	CreateSwapChain       uintptr
	CreateSoftwareAdapter uintptr
	EnumAdapters1         uintptr
	IsCurrent             uintptr
}

type dxgiAdapter1 struct {
	vtbl *dxgiAdapter1Vtbl
}

type dxgiAdapter1Vtbl struct {
	QueryInterface        uintptr
	AddRef                uintptr
	Release               uintptr
	SetPrivateData        uintptr
	SetPrivateDataIntf    uintptr
	GetPrivateData        uintptr
	GetParent             uintptr
	EnumOutputs           uintptr
	GetDesc               uintptr
	CheckInterfaceSupport uintptr
	GetDesc1              uintptr
}

type dxgiLUID struct {
	LowPart  uint32
	HighPart int32
}

type dxgiAdapterDesc1 struct {
	Description           [128]uint16
	VendorId              uint32
	DeviceId              uint32
	SubSysId              uint32
	Revision              uint32
	DedicatedVideoMemory  uintptr
	DedicatedSystemMemory uintptr
	SharedSystemMemory    uintptr
	AdapterLuid           dxgiLUID
	Flags                 uint32
}

// probeNativeHardware reads CPU, physical memory, and active DXGI display adapters directly via
// Win32 Kernel32/Registry/DXGI without spawning PowerShell CIM (~3s cold start) and without
// picking up uninstalled phantom GPUs from HKLM display class history.
// Returns (snapshot, false) only when core Win32/DXGI calls themselves fail so the caller can
// fall back to PowerShell CIM; integrated-only or CPU-only hosts succeed natively.
func probeNativeHardware() (hwSnapshot, bool) {
	cpuName := readWindowsCPUName()
	ramGB := readWindowsRAMGB()
	if cpuName == "" || ramGB <= 0 {
		return hwSnapshot{}, false
	}

	gpus, luids, ok := enumWindowsDXGIGPUs()
	if !ok {
		return hwSnapshot{}, false
	}

	return hwSnapshot{
		cpuName:  cpuName,
		ramGB:    ramGB,
		gpus:     gpus,
		gpuLUIDs: luids,
		at:       time.Now(),
	}, true
}

func readWindowsCPUName() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, winCPUKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()

	val, _, err := k.GetStringValue("ProcessorNameString")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(val)
}

func readWindowsRAMGB() float64 {
	var ms memoryStatusEx
	ms.Length = uint32(unsafe.Sizeof(ms))
	r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&ms)))
	if r1 == 0 || ms.TotalPhys == 0 {
		return 0
	}
	return roundOneDecimal(float64(ms.TotalPhys) / (1024 * 1024 * 1024))
}

func formatDXGILUIDPrefix(luid dxgiLUID) string {
	if luid.HighPart == 0 && luid.LowPart == 0 {
		return ""
	}
	return fmt.Sprintf("luid_0x%08x_0x%08x_", uint32(luid.HighPart), luid.LowPart)
}

func enumWindowsDXGIGPUs() ([]protocol.GPUInfo, []string, bool) {
	if err := procCreateDXGIFactory1.Find(); err != nil {
		return nil, nil, false
	}

	var factory *dxgiFactory1
	r1, _, _ := procCreateDXGIFactory1.Call(
		uintptr(unsafe.Pointer(&iidIDXGIFactory1)),
		uintptr(unsafe.Pointer(&factory)),
	)
	if int32(r1) < 0 || factory == nil || factory.vtbl == nil {
		return nil, nil, false
	}
	defer func() {
		_, _, _ = syscall.SyscallN(factory.vtbl.Release, uintptr(unsafe.Pointer(factory)))
	}()

	type dxgiHardwareKey struct {
		vendorID uint32
		deviceID uint32
		subSysID uint32
		revision uint32
		name     string
	}
	gpus := make([]protocol.GPUInfo, 0, 4)
	luids := make([]string, 0, 4)
	indexByHW := make(map[dxgiHardwareKey]int, 4)

	for idx := uintptr(0); idx < maxDXGIAdapters; idx++ {
		var adapter *dxgiAdapter1
		hr, _, _ := syscall.SyscallN(
			factory.vtbl.EnumAdapters1,
			uintptr(unsafe.Pointer(factory)),
			idx,
			uintptr(unsafe.Pointer(&adapter)),
		)
		if uint32(hr) == dxgiErrorNotFound {
			break
		}
		if int32(hr) < 0 || adapter == nil || adapter.vtbl == nil {
			return nil, nil, false
		}

		var desc dxgiAdapterDesc1
		descHR, _, _ := syscall.SyscallN(
			adapter.vtbl.GetDesc1,
			uintptr(unsafe.Pointer(adapter)),
			uintptr(unsafe.Pointer(&desc)),
		)
		_, _, _ = syscall.SyscallN(adapter.vtbl.Release, uintptr(unsafe.Pointer(adapter)))
		if int32(descHR) < 0 {
			continue
		}

		if desc.Flags&(dxgiAdapterFlagSoftware|dxgiAdapterFlagRemote) != 0 {
			continue
		}
		if desc.VendorId == dxgiVendorMicrosoft {
			continue
		}

		name := strings.TrimSpace(windows.UTF16ToString(desc.Description[:]))
		if name == "" || isVirtualDisplayAdapter(name, "") {
			continue
		}

		vramGB := roundOneDecimal(float64(desc.DedicatedVideoMemory) / (1024 * 1024 * 1024))
		vendor := classifyDXGIVendor(desc.VendorId, name)
		luidPrefix := formatDXGILUIDPrefix(desc.AdapterLuid)

		// Windows Indirect Display Drivers (Parsec/GameViewer/ToDesk) expose proxy DXGI adapters
		// with distinct LUIDs that clone the underlying physical GPU's PCI IDs and Description.
		hwKey := dxgiHardwareKey{
			vendorID: desc.VendorId,
			deviceID: desc.DeviceId,
			subSysID: desc.SubSysId,
			revision: desc.Revision,
			name:     strings.ToLower(name),
		}
		if prevIdx, dup := indexByHW[hwKey]; dup {
			if vramGB > gpus[prevIdx].VRAMGB {
				gpus[prevIdx].VRAMGB = vramGB
				gpus[prevIdx].IsDiscrete = isLikelyDiscreteGPU(gpus[prevIdx].Name, gpus[prevIdx].Vendor, vramGB)
				luids[prevIdx] = luidPrefix
			} else if luids[prevIdx] == "" && luidPrefix != "" {
				luids[prevIdx] = luidPrefix
			}
			continue
		}
		indexByHW[hwKey] = len(gpus)
		gpus = append(gpus, protocol.GPUInfo{
			Name:       name,
			Vendor:     vendor,
			VRAMGB:     vramGB,
			IsDiscrete: isLikelyDiscreteGPU(name, vendor, vramGB),
		})
		luids = append(luids, luidPrefix)
	}

	return gpus, luids, true
}

func classifyDXGIVendor(vendorID uint32, name string) string {
	switch vendorID {
	case 0x1002:
		return "amd"
	case 0x10DE:
		return "nvidia"
	case 0x8086:
		return "intel"
	default:
		return classifyVendor(name, "")
	}
}
