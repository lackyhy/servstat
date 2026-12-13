package main

// Просмотр баз SQLite (x-ui.db и любые другие .db) без sqlite3 и без cgo: агент сам читает формат
// файла — B-деревья таблиц, записи, страницы переполнения — и учитывает журнал -wal (последние
// подтверждённые изменения, которые ещё не перенесены в основной файл). Только чтение: файл
// открывается на чтение, ничего не блокируется и не меняется.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type sqlDB struct {
	f        *os.File
	pageSize int
	usable   int
	pages    int
	enc      int // 1 UTF-8, 2 UTF-16le, 3 UTF-16be
	wal      map[uint32][]byte
	walN     int
}

const sqlMaxPages = 1 << 22 // защита от зацикленных и повреждённых файлов

func sqlIsDB(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	b := make([]byte, 16)
	_, err = io.ReadFull(f, b)
	return err == nil && string(b) == "SQLite format 3\x00"
}

func sqlOpen(path string) (*sqlDB, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	h := make([]byte, 100)
	if _, err := io.ReadFull(f, h); err != nil || string(h[:16]) != "SQLite format 3\x00" {
		f.Close()
		return nil, errors.New("это не база SQLite")
	}
	db := &sqlDB{f: f, pageSize: int(binary.BigEndian.Uint16(h[16:])), enc: int(binary.BigEndian.Uint32(h[56:]))}
	if db.pageSize == 1 {
		db.pageSize = 65536
	}
	if db.pageSize < 512 || db.pageSize&(db.pageSize-1) != 0 {
		f.Close()
		return nil, errors.New("повреждённый заголовок базы")
	}
	db.usable = db.pageSize - int(h[20])
	if db.enc == 0 {
		db.enc = 1
	}
	if fi, err := f.Stat(); err == nil {
		db.pages = int(fi.Size() / int64(db.pageSize))
	}
	db.loadWAL(path + "-wal")
	return db, nil
}

func (db *sqlDB) Close() { db.f.Close() }

// loadWAL — страницы из подтверждённых транзакций журнала (кадры до последнего commit)
func (db *sqlDB) loadWAL(path string) {
	b, err := os.ReadFile(path)
	if err != nil || len(b) < 32 {
		return
	}
	magic := binary.BigEndian.Uint32(b)
	if magic != 0x377f0682 && magic != 0x377f0683 || int(binary.BigEndian.Uint32(b[8:])) != db.pageSize {
		return
	}
	s1, s2 := binary.BigEndian.Uint32(b[16:]), binary.BigEndian.Uint32(b[20:])
	committed, pending := map[uint32][]byte{}, map[uint32][]byte{}
	for off := 32; off+24+db.pageSize <= len(b); off += 24 + db.pageSize {
		fh := b[off : off+24]
		if binary.BigEndian.Uint32(fh[8:]) != s1 || binary.BigEndian.Uint32(fh[12:]) != s2 {
			break
		}
		pg := binary.BigEndian.Uint32(fh)
		pending[pg] = b[off+24 : off+24+db.pageSize]
		if size := binary.BigEndian.Uint32(fh[4:]); size != 0 { // кадр с commit
			for k, v := range pending {
				committed[k] = v
			}
			pending = map[uint32][]byte{}
			db.pages = int(size)
			db.walN++
		}
	}
	if len(committed) > 0 {
		db.wal = committed
	}
}

func (db *sqlDB) page(n uint32) ([]byte, error) {
	if n == 0 || int(n) > max(db.pages, 1)+1 && db.wal[n] == nil {
		return nil, fmt.Errorf("страница %d за пределами файла", n)
	}
	if p := db.wal[n]; p != nil {
		return p, nil
	}
	p := make([]byte, db.pageSize)
	if _, err := db.f.ReadAt(p, int64(n-1)*int64(db.pageSize)); err != nil {
		return nil, fmt.Errorf("страница %d: %v", n, err)
	}
	return p, nil
}

func sqlVarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < 9 && i < len(b); i++ {
		if i == 8 {
			return v<<8 | uint64(b[i]), 9
		}
		v = v<<7 | uint64(b[i]&0x7f)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return v, max(1, len(b))
}

// payload ячейки листа таблицы целиком (с переполнением)
func (db *sqlDB) payload(p []byte, off int, total uint64) ([]byte, error) {
	U, P := db.usable, int(total)
	X := U - 35
	local := P
	if P > X {
		M := (U-12)*32/255 - 23
		K := M + (P-M)%(U-4)
		local = M
		if K <= X {
			local = K
		}
	}
	if off+local > len(p) {
		return nil, errors.New("запись выходит за страницу")
	}
	out := append([]byte(nil), p[off:off+local]...)
	if local == P {
		return out, nil
	}
	if off+local+4 > len(p) {
		return nil, errors.New("нет ссылки на страницу переполнения")
	}
	next := binary.BigEndian.Uint32(p[off+local:])
	for seen := 0; next != 0 && len(out) < P; seen++ {
		if seen > sqlMaxPages {
			return nil, errors.New("зацикленные страницы переполнения")
		}
		op, err := db.page(next)
		if err != nil {
			return nil, err
		}
		next = binary.BigEndian.Uint32(op)
		n := min(U-4, P-len(out))
		out = append(out, op[4:4+n]...)
	}
	return out, nil
}

// walk — обход B-дерева таблицы по порядку rowid; fn возвращает false — остановиться
func (db *sqlDB) walk(root uint32, fn func(rowid int64, rec []byte) bool) error {
	seen := map[uint32]bool{}
	var rec func(pg uint32) (bool, error)
	rec = func(pg uint32) (bool, error) {
		if seen[pg] || len(seen) > sqlMaxPages {
			return false, errors.New("повреждённая база: страницы зациклены")
		}
		seen[pg] = true
		p, err := db.page(pg)
		if err != nil {
			return false, err
		}
		h := 0
		if pg == 1 {
			h = 100
		}
		typ := p[h]
		n := int(binary.BigEndian.Uint16(p[h+3:]))
		switch typ {
		case 0x0d: // лист таблицы
			for i := 0; i < n; i++ {
				c := int(binary.BigEndian.Uint16(p[h+8+2*i:]))
				if c >= len(p) {
					return false, errors.New("повреждённая страница")
				}
				size, a := sqlVarint(p[c:])
				rowid, b := sqlVarint(p[c+a:])
				pl, err := db.payload(p, c+a+b, size)
				if err != nil {
					return false, err
				}
				if !fn(int64(rowid), pl) {
					return true, nil
				}
			}
		case 0x05: // внутренняя страница таблицы
			for i := 0; i < n; i++ {
				c := int(binary.BigEndian.Uint16(p[h+12+2*i:]))
				if c+4 > len(p) {
					return false, errors.New("повреждённая страница")
				}
				if stop, err := rec(binary.BigEndian.Uint32(p[c:])); stop || err != nil {
					return stop, err
				}
			}
			return rec(binary.BigEndian.Uint32(p[h+8:]))
		default:
			return false, fmt.Errorf("страница %d — не таблица (тип %#x): таблица WITHOUT ROWID?", pg, typ)
		}
		return false, nil
	}
	_, err := rec(root)
	return err
}

// record — значения записи: nil, int64, float64, string, []byte
func (db *sqlDB) record(b []byte) []any {
	hs, n := sqlVarint(b)
	if int(hs) > len(b) {
		return nil
	}
	var types []uint64
	for i := n; i < int(hs); {
		t, k := sqlVarint(b[i:])
		types = append(types, t)
		i += k
	}
	out := make([]any, 0, len(types))
	pos := int(hs)
	ints := func(k int) int64 {
		if pos+k > len(b) {
			return 0
		}
		var v int64
		for i := 0; i < k; i++ {
			v = v<<8 | int64(b[pos+i])
		}
		if k < 8 && b[pos]&0x80 != 0 {
			v -= 1 << (8 * k)
		}
		return v
	}
	for _, t := range types {
		switch {
		case t == 0:
			out = append(out, nil)
		case t >= 1 && t <= 6:
			k := []int{0, 1, 2, 3, 4, 6, 8}[t]
			out = append(out, ints(k))
			pos += k
		case t == 7:
			if pos+8 <= len(b) {
				out = append(out, math.Float64frombits(binary.BigEndian.Uint64(b[pos:])))
			} else {
				out = append(out, nil)
			}
			pos += 8
		case t == 8:
			out = append(out, int64(0))
		case t == 9:
			out = append(out, int64(1))
		case t >= 12:
			k := int(t-12) / 2
			if pos+k > len(b) {
				k = max(0, len(b)-pos)
			}
			v := b[pos : pos+k]
			if t%2 == 1 {
				out = append(out, db.text(v))
			} else {
				out = append(out, append([]byte(nil), v...))
			}
			pos += k
		default:
			out = append(out, nil)
		}
	}
	return out
}

func (db *sqlDB) text(b []byte) string {
	if db.enc == 1 {
		return strings.ToValidUTF8(string(b), "�")
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		if db.enc == 2 {
			u[i] = binary.LittleEndian.Uint16(b[2*i:])
		} else {
			u[i] = binary.BigEndian.Uint16(b[2*i:])
		}
	}
	return string(utf16.Decode(u))
}

// ---------- схема ----------

type sqlCol struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	PK    bool   `json:"pk,omitempty"`
	Rowid bool   `json:"rowid,omitempty"` // INTEGER PRIMARY KEY — значение хранится как rowid
}

type sqlObj struct {
	Type    string   `json:"type"` // table, index, view, trigger
	Name    string   `json:"name"`
	Table   string   `json:"table"`
	Root    uint32   `json:"root"`
	SQL     string   `json:"sql"`
	Cols    []sqlCol `json:"cols,omitempty"`
	Rows    int64    `json:"rows"`
	NoRowid bool     `json:"noRowid,omitempty"`
	Err     string   `json:"err,omitempty"`
}

func sqlUnquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '`' && s[len(s)-1] == '`' || s[0] == '[' && s[len(s)-1] == ']' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// sqlCols — столбцы из CREATE TABLE (имя, тип, первичный ключ)
func sqlCols(create string) ([]sqlCol, bool) {
	a := strings.Index(create, "(")
	z := strings.LastIndex(create, ")")
	if a < 0 || z <= a {
		return nil, false
	}
	noRowid := strings.Contains(strings.ToUpper(create[z:]), "WITHOUT ROWID")
	body := create[a+1 : z]
	var parts []string
	depth, start, q := 0, 0, byte(0)
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '\'' || c == '"' || c == '`' || c == '[':
			q = c
			if c == '[' {
				q = ']'
			}
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == ',' && depth == 0:
			parts = append(parts, body[start:i])
			start = i + 1
		}
	}
	parts = append(parts, body[start:])
	var cols []sqlCol
	var pkNames []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		up := strings.ToUpper(p)
		if strings.HasPrefix(up, "PRIMARY KEY") {
			if i, j := strings.Index(p, "("), strings.LastIndex(p, ")"); i >= 0 && j > i {
				for _, n := range strings.Split(p[i+1:j], ",") {
					pkNames = append(pkNames, sqlUnquote(strings.Fields(n + " ")[0]))
				}
			}
			continue
		}
		if strings.HasPrefix(up, "CONSTRAINT") || strings.HasPrefix(up, "UNIQUE") || strings.HasPrefix(up, "CHECK") || strings.HasPrefix(up, "FOREIGN") {
			continue
		}
		name, rest := p, ""
		if p != "" && strings.ContainsRune("\"`['", rune(p[0])) {
			end := byte(p[0])
			if end == '[' {
				end = ']'
			}
			if k := strings.IndexByte(p[1:], end); k >= 0 {
				name, rest = p[:k+2], p[k+2:]
			}
		} else if k := strings.IndexAny(p, " \t\n\r"); k >= 0 {
			name, rest = p[:k], p[k:]
		}
		rest = strings.TrimSpace(rest)
		typ := ""
		for _, w := range strings.Fields(rest) {
			uw := strings.ToUpper(w)
			if uw == "PRIMARY" || uw == "NOT" || uw == "NULL" || uw == "DEFAULT" || uw == "UNIQUE" || uw == "CHECK" || uw == "REFERENCES" || uw == "COLLATE" || uw == "CONSTRAINT" || uw == "GENERATED" || uw == "AS" {
				break
			}
			typ += " " + w
		}
		typ = strings.TrimSpace(typ)
		pk := strings.Contains(strings.ToUpper(rest), "PRIMARY KEY")
		cols = append(cols, sqlCol{Name: sqlUnquote(name), Type: typ, PK: pk, Rowid: pk && strings.EqualFold(typ, "INTEGER")})
	}
	if len(pkNames) == 1 {
		for i := range cols {
			if strings.EqualFold(cols[i].Name, pkNames[0]) {
				cols[i].PK = true
				cols[i].Rowid = strings.EqualFold(cols[i].Type, "INTEGER")
			}
		}
	} else {
		for i := range cols {
			for _, n := range pkNames {
				if strings.EqualFold(cols[i].Name, n) {
					cols[i].PK = true
				}
			}
		}
	}
	if noRowid {
		for i := range cols {
			cols[i].Rowid = false
		}
	}
	return cols, noRowid
}

func (db *sqlDB) schema(count bool) ([]sqlObj, error) {
	var out []sqlObj
	err := db.walk(1, func(_ int64, rec []byte) bool {
		v := db.record(rec)
		if len(v) < 5 {
			return true
		}
		o := sqlObj{}
		o.Type, _ = v[0].(string)
		o.Name, _ = v[1].(string)
		o.Table, _ = v[2].(string)
		if r, ok := v[3].(int64); ok {
			o.Root = uint32(r)
		}
		o.SQL, _ = v[4].(string)
		if o.Type == "table" {
			o.Cols, o.NoRowid = sqlCols(o.SQL)
		}
		out = append(out, o)
		return true
	})
	if err != nil {
		return nil, err
	}
	// служебная таблица схемы — тоже показываем
	out = append(out, sqlObj{Type: "table", Name: "sqlite_master", Root: 1, SQL: "CREATE TABLE sqlite_master(type text, name text, tbl_name text, rootpage integer, sql text)",
		Cols: []sqlCol{{Name: "type", Type: "text"}, {Name: "name", Type: "text"}, {Name: "tbl_name", Type: "text"}, {Name: "rootpage", Type: "integer"}, {Name: "sql", Type: "text"}}})
	if count {
		for i := range out {
			o := &out[i]
			if o.Type != "table" || o.Root == 0 {
				continue
			}
			if o.NoRowid {
				o.Err = "таблица WITHOUT ROWID — просмотр не поддерживается"
				continue
			}
			if err := db.walk(o.Root, func(int64, []byte) bool { o.Rows++; return true }); err != nil {
				o.Err = err.Error()
			}
		}
	}
	return out, nil
}

// значение ячейки для JSON: текст обрезается до lim, двоичное — размер и начало в hex
func sqlCell(v any, lim int) any {
	switch x := v.(type) {
	case string:
		if lim > 0 && len(x) > lim {
			cut := lim
			for cut > 0 && !utf8.RuneStart(x[cut]) {
				cut--
			}
			return map[string]any{"text": x[:cut], "len": len(x)}
		}
		return x
	case []byte:
		h := fmt.Sprintf("% x", x[:min(len(x), 48)])
		if utf8.Valid(x) && !bytes.ContainsRune(x, 0) && len(x) > 0 {
			return map[string]any{"blob": len(x), "hex": h, "text": sqlCell(string(x), lim)}
		}
		return map[string]any{"blob": len(x), "hex": h}
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return fmt.Sprint(x)
		}
	}
	return v
}

func sqlRealAff(t string) bool {
	u := strings.ToUpper(t)
	return !strings.Contains(u, "INT") && (strings.Contains(u, "REAL") || strings.Contains(u, "FLOA") || strings.Contains(u, "DOUB"))
}

// rows — строки таблицы: со смещением, по подстроке q (во всех столбцах), не больше limit
func (db *sqlDB) rows(o sqlObj, offset, limit int, q string, rowid int64) (rows [][]any, ids []int64, total int, err error) {
	q = strings.ToLower(q)
	err = db.walk(o.Root, func(id int64, rec []byte) bool {
		if rowid != 0 && id != rowid {
			return true
		}
		v := db.record(rec)
		for len(v) < len(o.Cols) { // столбцы, добавленные позже ALTER TABLE, в старых записях отсутствуют
			v = append(v, nil)
		}
		for i, c := range o.Cols {
			if c.Rowid && i < len(v) && v[i] == nil {
				v[i] = id
			}
			// в столбцах REAL целые значения SQLite хранит как целые — показываем как дробные, как и сам SQLite
			if n, ok := v[i].(int64); ok && sqlRealAff(c.Type) {
				v[i] = float64(n)
			}
		}
		if q != "" {
			hit := false
			for _, x := range v {
				var s string
				switch y := x.(type) {
				case string:
					s = y
				case []byte:
					s = string(y)
				case nil:
				default:
					s = fmt.Sprint(y)
				}
				if strings.Contains(strings.ToLower(s), q) {
					hit = true
					break
				}
			}
			if !hit {
				return true
			}
		}
		if total >= offset && len(rows) < limit {
			rows = append(rows, v)
			ids = append(ids, id)
		}
		total++
		return total < 1_000_000
	})
	return
}

// ---------- API ----------

func sqliteRoutes(mux *http.ServeMux) {
	open := func(w http.ResponseWriter, r *http.Request) *sqlDB {
		p, err := cleanPath(r.URL.Query().Get("path"))
		if err == nil {
			var db *sqlDB
			if db, err = sqlOpen(p); err == nil {
				return db
			}
		}
		writeErr(w, 400, err.Error())
		return nil
	}
	mux.HandleFunc("GET /api/sqlite/schema", func(w http.ResponseWriter, r *http.Request) {
		db := open(w, r)
		if db == nil {
			return
		}
		defer db.Close()
		objs, err := db.schema(true)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		enc := map[int]string{1: "UTF-8", 2: "UTF-16le", 3: "UTF-16be"}[db.enc]
		writeJSON(w, map[string]any{"objects": objs, "pageSize": db.pageSize, "pages": db.pages, "encoding": enc, "walCommits": db.walN, "walPages": len(db.wal)})
	})
	mux.HandleFunc("GET /api/sqlite/rows", func(w http.ResponseWriter, r *http.Request) {
		db := open(w, r)
		if db == nil {
			return
		}
		defer db.Close()
		qv := r.URL.Query()
		objs, err := db.schema(false)
		if err != nil {
			writeErr(w, 400, err.Error())
			return
		}
		var o *sqlObj
		for i := range objs {
			if objs[i].Type == "table" && objs[i].Name == qv.Get("table") {
				o = &objs[i]
			}
		}
		if o == nil {
			writeErr(w, 404, "нет такой таблицы")
			return
		}
		if o.NoRowid {
			writeErr(w, 400, "таблица WITHOUT ROWID — просмотр не поддерживается")
			return
		}
		off, _ := strconv.Atoi(qv.Get("offset"))
		lim, _ := strconv.Atoi(qv.Get("limit"))
		if lim <= 0 || lim > 1000 {
			lim = 100
		}
		rowid, _ := strconv.ParseInt(qv.Get("rowid"), 10, 64)
		cut := 600
		if rowid != 0 {
			cut = 0 // одна строка — значения целиком
		}
		rows, ids, total, err := db.rows(*o, max(off, 0), lim, qv.Get("q"), rowid)
		if err != nil && len(rows) == 0 {
			writeErr(w, 400, err.Error())
			return
		}
		out := make([][]any, len(rows))
		for i, row := range rows {
			out[i] = make([]any, len(row))
			for j, v := range row {
				out[i][j] = sqlCell(v, cut)
			}
		}
		res := map[string]any{"cols": o.Cols, "rows": out, "ids": ids, "total": total}
		if err != nil {
			res["err"] = err.Error()
		}
		writeJSON(w, res)
	})
}
