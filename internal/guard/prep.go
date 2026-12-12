package guard

import "os"

func readMapped(path string) ([]byte, bool, error) {
	raw, err := os.ReadFile(path)
	return raw, false, err
}

// mats are nt's weight matrices, in the order the file has them.
func (nt *net) mats() []*qmat {
	var ms []*qmat
	for i := range nt.layers {
		l := &nt.layers[i]
		ms = append(ms, &l.qkv, &l.attnOut, &l.up, &l.down)
	}
	if nt.cls.k*nt.cls.n > 0 {
		ms = append(ms, &nt.cls)
	}
	return ms
}

// ONNX 存储行主序。加载时把每一列的权重连续排列，避免 Windows 上常驻的映射文件阻止替换。
func fillMats(ms []*qmat) {
	for _, m := range ms {
		m.w = make([]int8, m.k*m.n)
		m.sum = make([]int32, m.n)
		for col := range m.n {
			for row := range m.k {
				v := int8(m.src[0][row*m.n+col])
				m.w[col*m.k+row] = v
				m.sum[col] += int32(v)
			}
		}
		m.src = nil
	}
}
