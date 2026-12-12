package main

// Небольшой кодировщик QR (байтовый режим, коррекция M, версии 1–20) — без внешних зависимостей.
// Нужен, чтобы показать в настройках код для приложения на телефоне.

import (
	"errors"
	"fmt"
	"strings"
)

// коррекция M: байт коррекции на блок, блоков в группе 1 и их длина (в группе 2 блоки на байт длиннее)
var qrBlocksM = [21][4]int{{},
	{10, 1, 16, 0}, {16, 1, 28, 0}, {26, 1, 44, 0}, {18, 2, 32, 0}, {24, 2, 43, 0},
	{16, 4, 27, 0}, {18, 4, 31, 0}, {22, 2, 38, 2}, {22, 3, 36, 2}, {26, 4, 43, 1},
	{30, 1, 50, 4}, {22, 6, 36, 2}, {22, 8, 37, 1}, {24, 4, 40, 5}, {24, 5, 41, 5},
	{28, 7, 45, 3}, {28, 10, 46, 1}, {26, 9, 43, 4}, {26, 3, 44, 11}, {26, 3, 41, 13},
}

var qrAlign = [21][]int{nil, nil,
	{6, 18}, {6, 22}, {6, 26}, {6, 30}, {6, 34}, {6, 22, 38}, {6, 24, 42}, {6, 26, 46}, {6, 28, 50},
	{6, 30, 54}, {6, 32, 58}, {6, 34, 62}, {6, 26, 46, 66}, {6, 26, 48, 70}, {6, 26, 50, 74},
	{6, 30, 54, 78}, {6, 30, 56, 82}, {6, 30, 58, 86}, {6, 34, 62, 90},
}

type qrCode struct {
	size     int
	mod, fun [][]bool // [y][x]: тёмный модуль; служебный (не данные)
}

func qrDataCap(v int) int { b := qrBlocksM[v]; return b[1]*b[2] + b[3]*(b[2]+1) }

func qrEncode(text string) (*qrCode, error) {
	data := []byte(text)
	ver := 0
	for v := 1; v <= 20; v++ {
		cc := 8
		if v >= 10 {
			cc = 16
		}
		if 4+cc+8*len(data) <= qrDataCap(v)*8 {
			ver = v
			break
		}
	}
	if ver == 0 {
		return nil, errors.New("слишком длинный текст для QR")
	}
	// битовый поток: режим «байты», длина, данные, терминатор, добивка
	var bits []bool
	put := func(v, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, v>>i&1 == 1)
		}
	}
	put(4, 4)
	if ver >= 10 {
		put(len(data), 16)
	} else {
		put(len(data), 8)
	}
	for _, b := range data {
		put(int(b), 8)
	}
	capBits := qrDataCap(ver) * 8
	put(0, min(4, capBits-len(bits)))
	put(0, (8-len(bits)%8)%8)
	for p := 0; len(bits) < capBits; p ^= 1 {
		put([]int{0xEC, 0x11}[p], 8)
	}
	cw := make([]byte, capBits/8)
	for i, b := range bits {
		if b {
			cw[i/8] |= 0x80 >> (i % 8)
		}
	}
	// блоки и коррекция Рида — Соломона, затем чередование
	bl := qrBlocksM[ver]
	div := rsDivisor(bl[0])
	var blocks, eccs [][]byte
	off := 0
	for i := 0; i < bl[1]+bl[3]; i++ {
		n := bl[2]
		if i >= bl[1] {
			n++
		}
		blocks = append(blocks, cw[off:off+n])
		eccs = append(eccs, rsRemainder(cw[off:off+n], div))
		off += n
	}
	var all []byte
	for i := 0; i <= bl[2]; i++ {
		for _, b := range blocks {
			if i < len(b) {
				all = append(all, b[i])
			}
		}
	}
	for i := 0; i < bl[0]; i++ {
		for _, e := range eccs {
			all = append(all, e[i])
		}
	}

	q := &qrCode{size: ver*4 + 17}
	q.mod, q.fun = make([][]bool, q.size), make([][]bool, q.size)
	for y := range q.mod {
		q.mod[y], q.fun[y] = make([]bool, q.size), make([]bool, q.size)
	}
	q.drawFunction(ver)
	q.drawData(all)
	best, bestP := 0, -1
	for m := 0; m < 8; m++ {
		q.applyMask(m)
		q.drawFormat(m)
		if p := q.penalty(); bestP < 0 || p < bestP {
			best, bestP = m, p
		}
		q.applyMask(m) // маска — XOR, второй раз снимает
	}
	q.applyMask(best)
	q.drawFormat(best)
	return q, nil
}

func (q *qrCode) set(x, y int, dark bool) { q.mod[y][x], q.fun[y][x] = dark, true }

func (q *qrCode) drawFunction(ver int) {
	n := q.size
	for i := 0; i < n; i++ {
		q.set(6, i, i%2 == 0)
		q.set(i, 6, i%2 == 0)
	}
	for _, c := range [][2]int{{3, 3}, {n - 4, 3}, {3, n - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := c[0]+dx, c[1]+dy
				if x < 0 || y < 0 || x >= n || y >= n {
					continue
				}
				d := max(abs(dx), abs(dy))
				q.set(x, y, d != 2 && d != 4)
			}
		}
	}
	al := qrAlign[ver]
	for i, ay := range al {
		for j, ax := range al {
			if i == 0 && j == 0 || i == 0 && j == len(al)-1 || i == len(al)-1 && j == 0 {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					q.set(ax+dx, ay+dy, max(abs(dx), abs(dy)) != 1)
				}
			}
		}
	}
	q.drawFormat(0) // резервирует место; настоящие биты — после выбора маски
	if ver >= 7 {
		rem := ver
		for i := 0; i < 12; i++ {
			rem = rem<<1 ^ (rem>>11)*0x1F25
		}
		v := ver<<12 | rem
		for i := 0; i < 18; i++ {
			b := v>>i&1 == 1
			a, c := n-11+i%3, i/3
			q.set(a, c, b)
			q.set(c, a, b)
		}
	}
}

func (q *qrCode) drawFormat(mask int) {
	data := 0<<3 | mask // уровень M = 00
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ (rem>>9)*0x537
	}
	v := (data<<10 | rem) ^ 0x5412
	bit := func(i int) bool { return v>>i&1 == 1 }
	n := q.size
	for i := 0; i <= 5; i++ {
		q.set(8, i, bit(i))
	}
	q.set(8, 7, bit(6))
	q.set(8, 8, bit(7))
	q.set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		q.set(14-i, 8, bit(i))
	}
	for i := 0; i < 8; i++ {
		q.set(n-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		q.set(8, n-15+i, bit(i))
	}
	q.set(8, n-8, true)
}

func (q *qrCode) drawData(data []byte) {
	n, i := q.size, 0
	for right := n - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < n; vert++ {
			for j := 0; j < 2; j++ {
				x, y := right-j, vert
				if (right+1)&2 == 0 {
					y = n - 1 - vert
				}
				if !q.fun[y][x] && i < len(data)*8 {
					q.mod[y][x] = data[i>>3]>>(7-i&7)&1 == 1
					i++
				}
			}
		}
	}
}

func (q *qrCode) applyMask(m int) {
	for y := 0; y < q.size; y++ {
		for x := 0; x < q.size; x++ {
			var inv bool
			switch m {
			case 0:
				inv = (x+y)%2 == 0
			case 1:
				inv = y%2 == 0
			case 2:
				inv = x%3 == 0
			case 3:
				inv = (x+y)%3 == 0
			case 4:
				inv = (x/3+y/2)%2 == 0
			case 5:
				inv = x*y%2+x*y%3 == 0
			case 6:
				inv = (x*y%2+x*y%3)%2 == 0
			case 7:
				inv = ((x+y)%2+x*y%3)%2 == 0
			}
			if inv && !q.fun[y][x] {
				q.mod[y][x] = !q.mod[y][x]
			}
		}
	}
}

// штраф по правилам стандарта: длинные ряды, квадраты 2×2, похожее на искатель, перекос тёмного
func (q *qrCode) penalty() int {
	n, p, dark := q.size, 0, 0
	at := func(x, y int, row bool) bool {
		if row {
			return q.mod[y][x]
		}
		return q.mod[x][y]
	}
	for _, row := range []bool{true, false} {
		for a := 0; a < n; a++ {
			run := 0
			for b := 0; b < n; b++ {
				if b > 0 && at(b, a, row) == at(b-1, a, row) {
					run++
					if run == 5 {
						p += 3
					} else if run > 5 {
						p++
					}
				} else {
					run = 1
				}
				// 1011101 с четырьмя светлыми с одной из сторон
				if b+6 < n && at(b, a, row) && !at(b+1, a, row) && at(b+2, a, row) && at(b+3, a, row) && at(b+4, a, row) && !at(b+5, a, row) && at(b+6, a, row) {
					light := func(from, to int) bool {
						for k := from; k < to; k++ {
							if k >= 0 && k < n && at(k, a, row) {
								return false
							}
						}
						return true
					}
					if light(b-4, b) || light(b+7, b+11) {
						p += 40
					}
				}
			}
		}
	}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if q.mod[y][x] {
				dark++
			}
			if x+1 < n && y+1 < n {
				c := q.mod[y][x]
				if q.mod[y][x+1] == c && q.mod[y+1][x] == c && q.mod[y+1][x+1] == c {
					p += 3
				}
			}
		}
	}
	return p + abs(dark*20-n*n*10)/(n*n)*10
}

func (q *qrCode) SVG() string {
	const border = 4
	var b strings.Builder
	w := q.size + border*2
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges"><rect width="100%%" height="100%%" fill="#fff"/><path fill="#000" d="`, w, w)
	for y := 0; y < q.size; y++ {
		for x := 0; x < q.size; x++ {
			if q.mod[y][x] {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x+border, y+border)
			}
		}
	}
	b.WriteString(`"/></svg>`)
	return b.String()
}

func gfMul(x, y byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ (z>>7)*0x11D
		z ^= int(y>>i&1) * int(x)
	}
	return byte(z)
}

func rsDivisor(deg int) []byte {
	res := make([]byte, deg)
	res[deg-1] = 1
	root := byte(1)
	for i := 0; i < deg; i++ {
		for j := 0; j < deg; j++ {
			res[j] = gfMul(res[j], root)
			if j+1 < deg {
				res[j] ^= res[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	return res
}

func rsRemainder(data, div []byte) []byte {
	res := make([]byte, len(div))
	for _, b := range data {
		f := b ^ res[0]
		copy(res, res[1:])
		res[len(res)-1] = 0
		for i := range res {
			res[i] ^= gfMul(div[i], f)
		}
	}
	return res
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
