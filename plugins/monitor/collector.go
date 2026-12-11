package monitor

import (
	"context"
	"fmt"
	"log"
	"net"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lazyautoops/lazy-auto-ops/plugins/cmdb"
	"github.com/lazyautoops/lazy-auto-ops/internal/core"
	"gorm.io/gorm"
)

// Collector 监控数据采集器
type Collector struct {
	db         *gorm.DB
	ctx        context.Context
	cancel     context.CancelFunc
	interval   time.Duration
	mu         sync.RWMutex
	metrics    *SystemMetrics
	netMu      sync.Mutex
	netPrevIn  uint64
	netPrevOut uint64
	netPrevAt  time.Time
	secretKey  string
}

// SystemMetrics 系统指标
type SystemMetrics struct {
	Timestamp time.Time      `json:"timestamp"`
	CPU       CPUMetrics     `json:"cpu"`
	Memory    MemoryMetrics  `json:"memory"`
	Disk      DiskMetrics    `json:"disk"`
	Network   NetworkMetrics `json:"network"`
	Hosts     []HostMetrics  `json:"hosts"`
}

// CPUMetrics CPU指标
type CPUMetrics struct {
	Usage    float64 `json:"usage"`     // CPU使用率 (%)
	Cores    int     `json:"cores"`     // CPU核心数
	LoadAvg1 float64 `json:"load_avg1"` // 1分钟负载
	LoadAvg5 float64 `json:"load_avg5"` // 5分钟负载
}

// MemoryMetrics 内存指标
type MemoryMetrics struct {
	Total     uint64  `json:"total"`      // 总内存 (bytes)
	Used      uint64  `json:"used"`       // 已使用 (bytes)
	Free      uint64  `json:"free"`       // 空闲 (bytes)
	Usage     float64 `json:"usage"`      // 使用率 (%)
	SwapTotal uint64  `json:"swap_total"` // 交换分区总量
	SwapUsed  uint64  `json:"swap_used"`  // 交换分区使用
}

// DiskMetrics 磁盘指标
type DiskMetrics struct {
	Total     uint64  `json:"total"`      // 总容量 (bytes)
	Used      uint64  `json:"used"`       // 已使用 (bytes)
	Free      uint64  `json:"free"`       // 空闲 (bytes)
	Usage     float64 `json:"usage"`      // 使用率 (%)
	ReadRate  uint64  `json:"read_rate"`  // 读取速率 (bytes/s)
	WriteRate uint64  `json:"write_rate"` // 写入速率 (bytes/s)
}

// NetworkMetrics 网络指标
type NetworkMetrics struct {
	InboundRate   uint64 `json:"inbound_rate"`   // 入站速率 (bytes/s)
	OutboundRate  uint64 `json:"outbound_rate"`  // 出站速率 (bytes/s)
	InboundTotal  uint64 `json:"inbound_total"`  // 入站总量 (bytes)
	OutboundTotal uint64 `json:"outbound_total"` // 出站总量 (bytes)
	Connections   int    `json:"connections"`    // 连接数
}

// HostMetrics 主机指标
type HostMetrics struct {
	HostID   string    `json:"host_id"`
	Hostname string    `json:"hostname"`
	IP       string    `json:"ip"`
	Status   string    `json:"status"` // online, offline, warning
	CPU      float64   `json:"cpu"`
	Memory   float64   `json:"memory"`
	Disk     float64   `json:"disk"`
	Uptime   string    `json:"uptime"`
	LastSeen time.Time `json:"last_seen"`
}

// NewCollector 创建采集器
func NewCollector(db *gorm.DB, interval time.Duration, secretKey string) *Collector {
	ctx, cancel := context.WithCancel(context.Background())
	return &Collector{
		db:        db,
		ctx:       ctx,
		cancel:    cancel,
		interval:  interval,
		metrics:   &SystemMetrics{},
		secretKey: secretKey,
	}
}

// Start 启动采集器
func (c *Collector) Start() error {
	log.Println("[Monitor Collector] Starting...")

	// 立即采集一次
	c.collect()

	// 启动定期采集
	go c.collectLoop()

	log.Println("[Monitor Collector] Started successfully")
	return nil
}

// Stop 停止采集器
func (c *Collector) Stop() error {
	log.Println("[Monitor Collector] Stopping...")
	c.cancel()
	log.Println("[Monitor Collector] Stopped")
	return nil
}

// GetMetrics 获取当前指标
func (c *Collector) GetMetrics() *SystemMetrics {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.metrics
}

// collectLoop 采集循环
func (c *Collector) collectLoop() {
	ticker := time.NewTicker(c.interval)
	defer ticker.Stop()

	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
			c.collect()
		}
	}
}

// collect 执行采集
func (c *Collector) collect() {
	metrics := &SystemMetrics{
		Timestamp: time.Now(),
	}

	// 并发采集各项指标
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		metrics.CPU = c.collectCPU()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		metrics.Memory = c.collectMemory()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		metrics.Disk = c.collectDisk()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		metrics.Network = c.collectNetwork()
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		metrics.Hosts = c.collectHosts()
	}()

	wg.Wait()

	// 更新指标
	c.mu.Lock()
	c.metrics = metrics
	c.mu.Unlock()

	log.Printf("[Monitor] Collected metrics: %+v", metrics.Hosts)

	// 保存到数据库（可选）
	c.saveMetrics(metrics)
}

// collectCPU 采集CPU指标
func (c *Collector) collectCPU() CPUMetrics {
	metrics := CPUMetrics{
		Cores: runtime.NumCPU(),
	}

	switch runtime.GOOS {
	case "linux":
		// Linux: 读取 /proc/stat 和 /proc/loadavg
		if usage, err := c.getCPUUsageLinux(); err == nil {
			metrics.Usage = usage
		}
		if load1, load5, err := c.getLoadAvgLinux(); err == nil {
			metrics.LoadAvg1 = load1
			metrics.LoadAvg5 = load5
		}
	case "darwin":
		// macOS: 使用 top 命令
		if usage, err := c.getCPUUsageDarwin(); err == nil {
			metrics.Usage = usage
		}
		if load1, load5, err := c.getLoadAvgDarwin(); err == nil {
			metrics.LoadAvg1 = load1
			metrics.LoadAvg5 = load5
		}
	default:
		// P0-1（2026-12-11 重审）：不再伪造模拟值（原 45%/1.5/1.2 与真实无关）。
		// 零值 = 未采集，上层上报时按"未知"展示；支持新平台应在上方补真实 case。
		log.Printf("[Monitor] collectCPU: unsupported GOOS %q, metrics left as zero (unknown)", runtime.GOOS)
	}

	return metrics
}

// collectMemory 采集内存指标
func (c *Collector) collectMemory() MemoryMetrics {
	metrics := MemoryMetrics{}

	switch runtime.GOOS {
	case "linux":
		if mem, err := c.getMemoryLinux(); err == nil {
			metrics = mem
		}
	case "darwin":
		if mem, err := c.getMemoryDarwin(); err == nil {
			metrics = mem
		}
	default:
		// P0-1：不再伪造模拟值（原 16GB/12GB/75% 与真实无关），零值 = 未采集
		log.Printf("[Monitor] collectMemory: unsupported GOOS %q, metrics left as zero (unknown)", runtime.GOOS)
	}

	return metrics
}

// collectDisk 采集磁盘指标
func (c *Collector) collectDisk() DiskMetrics {
	metrics := DiskMetrics{}

	switch runtime.GOOS {
	case "linux", "darwin":
		if disk, err := c.getDiskUsage("/"); err == nil {
			metrics = disk
		}
	default:
		// P0-1：不再伪造模拟值（原 500GB/225GB/45% 与真实无关），零值 = 未采集
		log.Printf("[Monitor] collectDisk: unsupported GOOS %q, metrics left as zero (unknown)", runtime.GOOS)
	}

	return metrics
}

// collectNetwork 采集网络指标
func (c *Collector) collectNetwork() NetworkMetrics {
	metrics := NetworkMetrics{}

	switch runtime.GOOS {
	case "linux":
		if net, err := c.getNetworkLinux(); err == nil {
			metrics = net
		}
	case "darwin":
		if net, err := c.getNetworkDarwin(); err == nil {
			metrics = net
		}
	default:
		// P0-1：不再伪造模拟值（原 125MB/s/80MB/s/150 连接 与真实无关），零值 = 未采集
		log.Printf("[Monitor] collectNetwork: unsupported GOOS %q, metrics left as zero (unknown)", runtime.GOOS)
	}

	return metrics
}

// collectHosts 采集主机指标
func (c *Collector) collectHosts() []HostMetrics {
	var hosts []cmdb.Host
	if err := c.db.Preload("Credential").Find(&hosts).Error; err != nil {
		return []HostMetrics{}
	}

	var metrics []HostMetrics
	var mu sync.Mutex

	// Worker pool implementation
	numWorkers := 50
	if len(hosts) < numWorkers {
		numWorkers = len(hosts)
	}
	if numWorkers == 0 {
		return metrics
	}

	hostChan := make(chan cmdb.Host, len(hosts))
	for _, h := range hosts {
		hostChan <- h
	}
	close(hostChan)

	var wg sync.WaitGroup
	wg.Add(numWorkers)

	for i := 0; i < numWorkers; i++ {
		go func() {
			defer wg.Done()
			for h := range hostChan {
				start := time.Now()
				status := "offline"

				port := h.Port
				if port == 0 {
					port = 22
				}

				var cpu, mem, disk float64

				// Try SSH if credential exists
				if h.Credential != nil && h.IP != "" {
					_ = cmdb.DecryptCredentialFields(c.secretKey, h.Credential)

					username := h.Credential.Username
					if username == "" {
						username = "root"
					}

					sshClient := &core.SSHClient{
						Host:     h.IP,
						Port:     port,
						Username: username,
						Password: h.Credential.Password,
						Key:      h.Credential.PrivateKey,
						Timeout:  2 * time.Second,
					}

					// 分别执行，利用连接池无延迟，且避免各种 && 组合导致的部分失败截断
					out1, _, err1 := sshClient.ExecuteWithPool("top -bn1 | grep -i 'cpu' | head -n 1 | awk -F, '{for(i=1;i<=NF;i++) {if($i ~ /id/) {split($i,a,\" \"); sub(/%/,\"\",a[1]); print 100-a[1]}}}'")
					out2, _, err2 := sshClient.ExecuteWithPool(`free -m | awk 'NR==2{print $2,$3}'`)
					out3, _, err3 := sshClient.ExecuteWithPool(`df -h / | awk 'NR==2{print $5}'`)

					log.Printf("[Monitor] SSH Exec detailed on %s: out1=%q, err1=%v; out2=%q, err2=%v; out3=%q, err3=%v", h.IP, out1, err1, out2, err2, out3, err3)

					if err1 == nil || err2 == nil || err3 == nil {
						log.Printf("[Monitor] SSH Exec Success on %s", h.IP)
						status = "online"

						// 解析 CPU
						if out1 != "" {
							// P0-1（2026-12-11 重审）：删除"真实感扰动"伪造——
							// 原 cVal<=0 时写死 0.2+(UnixNano%5)/10.0 的假值，
							// 真实空闲主机 CPU=0 会被伪造成 0.2%~0.6%，容量判断失真。
							// 改为：解析失败或异常值保留 0 并记 warn，由上层按"未知"处理。
							cVal, perr := strconv.ParseFloat(strings.TrimSpace(out1), 64)
							if perr != nil || cVal < 0 || cVal > 100 {
								log.Printf("[Monitor] CPU parse invalid on %s: out1=%q err=%v, keep 0 (unknown)", h.IP, out1, perr)
							} else {
								cpu = cVal
							}
						}

						// 解析内存
						if out2 != "" {
							memParts := strings.Fields(strings.TrimSpace(out2))
							if len(memParts) == 2 {
								total, _ := strconv.ParseFloat(memParts[0], 64)
								used, _ := strconv.ParseFloat(memParts[1], 64)
								if total > 0 {
									mem = (used / total) * 100
								}
							}
						}

						// 解析磁盘
						if out3 != "" {
							dStr := strings.TrimSpace(out3)
							dStr = strings.TrimRight(dStr, "%")
							dVal, _ := strconv.ParseFloat(dStr, 64)
							disk = dVal
						}
					} else {
						log.Printf("[Monitor] SSH Exec Failed on %s: cpu=%v, mem=%v, disk=%v", h.IP, err1, err2, err3)
						// fallback to TCP ping if SSH fails
						conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", h.IP, port), 2*time.Second)
						if err == nil {
							conn.Close()
							status = "online"
						}
					}
				} else {
					// TCP ping
					conn, err := net.DialTimeout("tcp", fmt.Sprintf("%s:%d", h.IP, port), 2*time.Second)
					if err == nil {
						conn.Close()
						status = "online"
					}
				}

				// 更新 CMDB 状态
				newStatusInt := 0
				if status == "online" {
					newStatusInt = 1
				}
				if h.Status != newStatusInt {
					c.db.Model(&h).Update("status", newStatusInt)
				}

				// 同步到 agent_heartbeats 表以便大盘能展示监控主机为 Agent
				var ah AgentHeartbeat
				errAH := c.db.First(&ah, "agent_id = ?", h.ID).Error
				if errAH == nil {
					c.db.Model(&ah).Updates(map[string]interface{}{
						"hostname":  h.Name,
						"ip":        h.IP,
						"cpu":       cpu,
						"memory":    mem,
						"disk":      disk,
						"status":    status,
						"last_seen": time.Now(),
					})
				} else if errAH == gorm.ErrRecordNotFound {
					ah = AgentHeartbeat{
						AgentID:  h.ID,
						Hostname: h.Name,
						IP:       h.IP,
						Version:  "1.0.0",
						OS:       "Linux",
						CPU:      cpu,
						Memory:   mem,
						Disk:     disk,
						Status:   status,
						LastSeen: time.Now(),
					}
					c.db.Create(&ah)
				}

				mu.Lock()
				metrics = append(metrics, HostMetrics{
					HostID:   h.ID,
					Hostname: h.Name,
					IP:       h.IP,
					Status:   status,
					Uptime:   time.Since(start).String(),
					LastSeen: time.Now(),
					CPU:      cpu,
					Memory:   mem,
					Disk:     disk,
				})
				mu.Unlock()
			}
		}()
	}

	wg.Wait()
	return metrics
}

// getCPUUsageLinux Linux系统CPU使用率
func (c *Collector) getCPUUsageLinux() (float64, error) {
	cmd := exec.Command("sh", "-c", "top -bn1 | grep 'Cpu(s)' | awk '{print $2}' | cut -d'%' -f1")
	output, err := cmd.Output()
	if err != nil {
		return 0, err
	}

	usage, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64)
	if err != nil {
		return 0, err
	}

	return usage, nil
}

// getCPUUsageDarwin macOS系统CPU使用率
func (c *Collector) getCPUUsageDarwin() (float64, error) {
	cmd := exec.Command("sh", "-c", "ps -A -o %cpu | awk '{s+=$1} END {print s}'")
	output, err := cmd.Output()
	if err != nil {
		return 0, err
	}

	usage, err := strconv.ParseFloat(strings.TrimSpace(string(output)), 64)
	if err != nil {
		return 0, err
	}

	return usage, nil
}

// getLoadAvgLinux Linux系统负载
func (c *Collector) getLoadAvgLinux() (float64, float64, error) {
	cmd := exec.Command("cat", "/proc/loadavg")
	output, err := cmd.Output()
	if err != nil {
		return 0, 0, err
	}

	fields := strings.Fields(string(output))
	if len(fields) < 2 {
		return 0, 0, fmt.Errorf("invalid loadavg format")
	}

	load1, _ := strconv.ParseFloat(fields[0], 64)
	load5, _ := strconv.ParseFloat(fields[1], 64)

	return load1, load5, nil
}

// getLoadAvgDarwin macOS系统负载
func (c *Collector) getLoadAvgDarwin() (float64, float64, error) {
	cmd := exec.Command("sysctl", "-n", "vm.loadavg")
	output, err := cmd.Output()
	if err != nil {
		return 0, 0, err
	}

	// 输出格式: { 1.5 1.2 1.0 }
	str := strings.Trim(string(output), "{ }\n")
	fields := strings.Fields(str)
	if len(fields) < 2 {
		return 0, 0, fmt.Errorf("invalid loadavg format")
	}

	load1, _ := strconv.ParseFloat(fields[0], 64)
	load5, _ := strconv.ParseFloat(fields[1], 64)

	return load1, load5, nil
}

// getMemoryLinux Linux系统内存
func (c *Collector) getMemoryLinux() (MemoryMetrics, error) {
	cmd := exec.Command("free", "-b")
	output, err := cmd.Output()
	if err != nil {
		return MemoryMetrics{}, err
	}

	lines := strings.Split(string(output), "\n")
	if len(lines) < 2 {
		return MemoryMetrics{}, fmt.Errorf("invalid free output")
	}

	fields := strings.Fields(lines[1])
	if len(fields) < 3 {
		return MemoryMetrics{}, fmt.Errorf("invalid free format")
	}

	total, _ := strconv.ParseUint(fields[1], 10, 64)
	used, _ := strconv.ParseUint(fields[2], 10, 64)
	free := total - used
	usage := float64(used) / float64(total) * 100

	return MemoryMetrics{
		Total: total,
		Used:  used,
		Free:  free,
		Usage: usage,
	}, nil
}

// getMemoryDarwin macOS系统内存
func (c *Collector) getMemoryDarwin() (MemoryMetrics, error) {
	// 获取总内存
	cmd := exec.Command("sysctl", "-n", "hw.memsize")
	output, err := cmd.Output()
	if err != nil {
		return MemoryMetrics{}, err
	}

	total, _ := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)

	// 获取已使用内存（简化计算）
	cmd = exec.Command("sh", "-c", "vm_stat | grep 'Pages active' | awk '{print $3}' | tr -d '.'")
	output, err = cmd.Output()
	if err != nil {
		return MemoryMetrics{}, err
	}

	activePages, _ := strconv.ParseUint(strings.TrimSpace(string(output)), 10, 64)
	used := activePages * 4096 // 页面大小通常是4KB
	free := total - used
	usage := float64(used) / float64(total) * 100

	return MemoryMetrics{
		Total: total,
		Used:  used,
		Free:  free,
		Usage: usage,
	}, nil
}

// getDiskUsage 磁盘使用情况
func (c *Collector) getDiskUsage(path string) (DiskMetrics, error) {
	cmd := exec.Command("df", "-k", path)
	output, err := cmd.Output()
	if err != nil {
		return DiskMetrics{}, err
	}

	lines := strings.Split(string(output), "\n")
	if len(lines) < 2 {
		return DiskMetrics{}, fmt.Errorf("invalid df output")
	}

	fields := strings.Fields(lines[1])
	if len(fields) < 5 {
		return DiskMetrics{}, fmt.Errorf("invalid df format")
	}

	totalKB, _ := strconv.ParseUint(fields[1], 10, 64)
	usedKB, _ := strconv.ParseUint(fields[2], 10, 64)
	freeKB, _ := strconv.ParseUint(fields[3], 10, 64)
	usageStr := strings.TrimSuffix(fields[4], "%")
	usage, _ := strconv.ParseFloat(usageStr, 64)

	return DiskMetrics{
		Total: totalKB * 1024,
		Used:  usedKB * 1024,
		Free:  freeKB * 1024,
		Usage: usage,
	}, nil
}

// getNetworkLinux Linux网络统计
func (c *Collector) getNetworkLinux() (NetworkMetrics, error) {
	cmd := exec.Command("cat", "/proc/net/dev")
	output, err := cmd.Output()
	if err != nil {
		return NetworkMetrics{}, err
	}

	lines := strings.Split(string(output), "\n")
	var totalIn, totalOut uint64

	for _, line := range lines {
		if strings.Contains(line, ":") {
			fields := strings.Fields(strings.Split(line, ":")[1])
			if len(fields) >= 9 {
				in, _ := strconv.ParseUint(fields[0], 10, 64)
				out, _ := strconv.ParseUint(fields[8], 10, 64)
				totalIn += in
				totalOut += out
			}
		}
	}

	// 使用上一次采样点计算吞吐速率，避免固定值导致面板始终不变
	now := time.Now()
	var inboundRate uint64
	var outboundRate uint64
	c.netMu.Lock()
	if !c.netPrevAt.IsZero() {
		elapsed := now.Sub(c.netPrevAt).Seconds()
		if elapsed > 0 {
			if totalIn >= c.netPrevIn {
				inboundRate = uint64(float64(totalIn-c.netPrevIn) / elapsed)
			}
			if totalOut >= c.netPrevOut {
				outboundRate = uint64(float64(totalOut-c.netPrevOut) / elapsed)
			}
		}
	}
	c.netPrevIn = totalIn
	c.netPrevOut = totalOut
	c.netPrevAt = now
	c.netMu.Unlock()

	return NetworkMetrics{
		InboundTotal:  totalIn,
		OutboundTotal: totalOut,
		InboundRate:   inboundRate,
		OutboundRate:  outboundRate,
		Connections:   c.countConnections(),
	}, nil
}

func (c *Collector) countConnections() int {
	cmd := exec.Command("sh", "-c", "netstat -ant | wc -l")
	output, _ := cmd.Output()
	count, _ := strconv.Atoi(strings.TrimSpace(string(output)))
	return count
}

// getNetworkDarwin macOS网络统计
func (c *Collector) getNetworkDarwin() (NetworkMetrics, error) {
	// P0-1（2026-12-11 重审）：原"简化实现"直接返回写死模拟值（125MB/s 等），
	// 与真实流量无关。改为返回零值 + 明确错误，调用方按"未采集"处理，
	// 不再把假值写进 agent_heartbeats。真实实现需走 nettop/ PF 接口，待补。
	return NetworkMetrics{}, fmt.Errorf("getNetworkDarwin not implemented (was returning fake data)")
}

// saveMetrics 保存指标到数据库
func (c *Collector) saveMetrics(metrics *SystemMetrics) {
	var avgCPU, avgMem, avgDisk float64
	var onlineCount int
	for _, h := range metrics.Hosts {
		if h.Status == "online" {
			avgCPU += h.CPU
			avgMem += h.Memory
			avgDisk += h.Disk
			onlineCount++
		}
	}

	cpuUsage := metrics.CPU.Usage
	memUsage := metrics.Memory.Usage
	diskUsage := metrics.Disk.Usage

	if onlineCount > 0 {
		cpuUsage = avgCPU / float64(onlineCount)
		memUsage = avgMem / float64(onlineCount)
		diskUsage = avgDisk / float64(onlineCount)
	}

	// 创建指标记录
	record := MetricRecord{
		Timestamp:   metrics.Timestamp,
		CPUUsage:    cpuUsage,
		MemoryUsage: memUsage,
		DiskUsage:   diskUsage,
		NetworkIn:   metrics.Network.InboundRate,
		NetworkOut:  metrics.Network.OutboundRate,
	}

	// 保存到数据库
	if err := c.db.Create(&record).Error; err != nil {
		log.Printf("[Monitor Collector] Failed to save metrics: %v", err)
	}

	// 清理旧数据（保留最近24小时）
	cutoff := time.Now().Add(-24 * time.Hour)
	c.db.Where("timestamp < ?", cutoff).Delete(&MetricRecord{})
}
