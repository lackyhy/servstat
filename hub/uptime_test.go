package main

import "testing"

// короткие пропуски — не простой; длинный — простой, кроме часов, где агент работал
func TestDownSpans(t *testing.T) {
	const m = int64(60e3)
	var mins []int64
	for i := int64(0); i < 600; i++ { // 10 часов поминутно
		if i >= 100 && i < 103 { // 3 минуты — перезапуск хаба
			continue
		}
		if i >= 200 && i < 230 { // 30 минут — простой
			continue
		}
		mins = append(mins, i*m)
	}
	sp, first := downSpans(mins, nil, 599*m, true)
	if first != 0 || len(sp) != 1 || sp[0].b-sp[0].a != 30*m {
		t.Fatalf("%v", sp)
	}
	// тот же простой, но за этот час есть часовая точка — агент работал (хаб был выключен)
	sp, _ = downSpans(mins, []int64{3 * 60 * m}, 599*m, true)
	if len(sp) != 0 {
		t.Fatalf("часы с данными не вычтены: %v", sp)
	}
	// сейчас без связи 20 минут
	sp, _ = downSpans(mins, nil, 620*m, false)
	if len(sp) != 2 || sp[1].b-sp[1].a != 20*m {
		t.Fatalf("текущий простой: %v", sp)
	}
}
