package handler

import "testing"

func TestCityDistricts(t *testing.T) {
	for alias, want := range map[string]string{
		"с.Бистрица": "с. Бистрица", "Pancharevo": "с. Панчарево", "Krivina Village": "с. Кривина",
		"Герман": "с. Герман", "гр.Банкя": "гр. Банкя", "Buhovo": "гр. Бухово",
		"в.з. Банкя": "в.з. Банкя", "Лозен": "Лозен", "Dolni Lozen": "с. Долни Лозен",
		"Fakulteta": "Факултета", "КВ. КАМБАНИТЕ": "Камбаните", "Бели Брези": "Белите брези",
		"v.z.Simeonovo - Dragalevtsi": "в.з. Симеоново - Драгалевци", "village Pancharevo": "с. Панчарево",
		"Industrial Zone Slatina": "СПЗ Слатина", "Slatina": "Слатина", "Vrubnitsa": "Връбница", "Vrabnitsa 1": "Връбница 1",
	} {
		if got := cityName(alias); got != want {
			t.Errorf("%s became %s, expected %s", alias, got, want)
		}
	}
}
