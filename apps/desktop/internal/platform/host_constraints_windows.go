//go:build windows

package platform

import (
	"math"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

type processorPowerInformation struct {
	number, maxMHz, currentMHz, limitMHz, maxIdle, currentIdle uint32
}

// WatchHostConstraints samples the OS processor-power counters independently of
// battery status. Idle periods and short bursts cannot pause background work;
// only sustained filtered constraints change the reported speed limit.
func WatchHostConstraints(changed func(HostConstraints)) func() {
	done := make(chan struct{})
	var once sync.Once
	changed(HostConstraints{ThermalState: "unknown", SpeedLimit: 100})
	go func() {
		query := syscall.NewLazyDLL("powrprof.dll").NewProc("CallNtPowerInformation")
		if query.Find() != nil {
			return
		}
		processors := make([]processorPowerInformation, max(1, runtime.NumCPU()))
		var samples [10]int
		count, offset, sum, previous := 0, 0, 0, 100
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
			}
			// These are the documented SystemPowerInformation and
			// ProcessorInformation buffers, with their native DWORD alignment.
			var power struct {
				maxIdle, idle, remaining uint32
				cooling                  byte
				padding                  [3]byte
			}
			status, _, _ := query.Call(12, 0, 0, uintptr(unsafe.Pointer(&power)), unsafe.Sizeof(power))
			limit := 100
			if int32(status) >= 0 {
				status, _, _ = query.Call(11, 0, 0, uintptr(unsafe.Pointer(&processors[0])), uintptr(len(processors))*unsafe.Sizeof(processors[0]))
				load, valid := float32(0), int32(status) >= 0
				if valid {
					for _, processor := range processors {
						if processor.maxIdle == 0 || processor.currentIdle > processor.maxIdle {
							valid = false
							break
						}
						load += float32(processor.maxIdle-processor.currentIdle) / float32(processor.maxIdle)
					}
				}
				if valid {
					load /= float32(len(processors))
				}
				if !valid || power.idle > 90 || load < .1 {
					count, offset, sum = 0, 0, 0
				} else {
					sample := int(math.Ceil(float64(100 * (1 - load))))
					if previous < 100 && sample == 100 {
						count, offset, sum = 0, 0, 0
					} else {
						if count == len(samples) {
							sum -= samples[offset]
						} else {
							count++
						}
						samples[offset] = sample
						sum += sample
						offset = (offset + 1) % len(samples)
						if count == len(samples) {
							limit = sum / count
						}
					}
				}
			}
			if previous != limit {
				previous = limit
				select {
				case <-done:
					return
				default:
				}
				changed(HostConstraints{ThermalState: "unknown", SpeedLimit: limit})
			}
		}
	}()
	return func() { once.Do(func() { close(done) }) }
}
