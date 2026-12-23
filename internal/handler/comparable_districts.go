package handler

import "strings"

// Reviewed city aliases. The first entry is the display label. Unknown
// labels remain distinct, including villages and numbered subdivisions.
var cityAliases = func() map[string]string {
	groups := [][]string{
		{"Факултета", "Fakulteta"},
		{"Камбаните", "Kambanite"},
		{"Връбница", "Vrubnitsa", "Vrabnitsa"},
		{"в.з. Врана - Лозен", "в.з.Врана - Лозен"},
		{"в.з. Бункера", "в.з.Бункера", "Bunkera"},
		{"м-т Детски град", "Detski grad area"},
		{"СПЗ Слатина", "Industrial Zone Slatina"},
		{"гр. Ботевград", "city Botevgrad"},
		{"с. Неделево", "village Nedelevo"},
		{"Бъкстон", "Bakston", "Buxton"},
		{"Банишора", "Banishora"},
		{"Белите брези", "Бели брези", "Beli brezi", "Belite brezi", "Belite Brezi"},
		{"Борово", "Borovo"},
		{"Ботунец", "Botunets"},
		{"Бояна", "Boyana"},
		{"Център", "Center", "Tsentar", "Centre"},
		{"Дървеница", "Darvenitsa", "Durvenitsa"},
		{"Дианабад", "Dianabad"},
		{"Докторски паметник", "Doktorski pametnik"},
		{"Драгалевци", "Dragalevtsi"},
		{"Дружба 1", "Druzhba 1"},
		{"Дружба 2", "Druzhba 2"},
		{"Фондови жилища", "Fondovi Zhilishta"},
		{"Гео Милев", "Geo Milev"},
		{"Горна баня", "Gorna Banya", "Горна Баня"},
		{"Горубляне", "Gorublyane"},
		{"Гоце Делчев", "Gotse Delchev"},
		{"Градина", "Gradina"},
		{"Хаджи Димитър", "Hadji Dimitar", "Hadzhi Dimitar"},
		{"Хиподрума", "Hipodruma"},
		{"Хладилника", "Hladilnika"},
		{"Илинден", "Ilinden"},
		{"Иван Вазов", "Ivan Vazov"},
		{"Изгрев", "Izgrev"},
		{"Изток", "Iztok"},
		{"Карпузица", "Karpuzitsa"},
		{"Княжево", "Knyazhevo"},
		{"Красна поляна 1", "Krasna polyana 1"},
		{"Красна поляна 2", "Krasna polyana 2"},
		{"Красна поляна 3", "Krasna polyana 3"},
		{"Красно село", "Krasno village", "Krasno Selo"},
		{"Кръстова вада", "Krastova Vada", "Krustova Vada"},
		{"Лагера", "Lagera"},
		{"Левски", "Levski"},
		{"Левски Г", "Levski G"},
		{"Левски В", "Levski V"},
		{"Лозенец", "Lozenets"},
		{"Люлин 1", "Lyulin 1"},
		{"Люлин 10", "Lyulin 10"},
		{"Люлин 2", "Lyulin 2"},
		{"Люлин 3", "Lyulin 3"},
		{"Люлин 4", "Lyulin 4"},
		{"Люлин 5", "Lyulin 5"},
		{"Люлин 6", "Lyulin 6"},
		{"Люлин 8", "Lyulin 8"},
		{"Люлин 9", "Lyulin 9"},
		{"Люлин - център", "Lyulin - tsentar", "Люлин Център"},
		{"Малинова долина", "Malinova dolina", "Malinova Dolina", "Малинова Долина"},
		{"Манастирски ливади", "Manastirski Livadi"},
		{"Медицинска академия", "Meditsinska akademiya"},
		{"Младост 1", "Mladost 1"},
		{"Младост 1А", "Mladost 1A", "Младост 1а", "Mladost 1a"},
		{"Младост 2", "Mladost 2"},
		{"Младост 3", "Mladost 3"},
		{"Младост 4", "Mladost 4"},
		{"Модерно предградие", "Moderno predgradie", "Moderno Predgradie"},
		{"м-т Гърдова глава", "m-t Gardova glava", "Gardova glava"},
		{"Мусагеница", "Musagenitsa"},
		{"Надежда 1", "Nadezhda 1"},
		{"Надежда 2", "Nadezhda 2"},
		{"Надежда 3", "Nadezhda 3"},
		{"Надежда 4", "Nadezhda 4"},
		{"Обеля", "Obelya"},
		{"Обеля 1", "Obelya 1"},
		{"Обеля 2", "Obelya 2"},
		{"Оборище", "Oborishte"},
		{"Орландовци", "Orlandovtsi"},
		{"Овча купел", "Ovcha Kupel"},
		{"Овча купел 1", "Ovcha Kupel 1"},
		{"Овча купел 2", "Ovcha Kupel 2"},
		{"Павлово", "Pavlovo"},
		{"Подуяне", "Poduyane"},
		{"Полигона", "Poligona"},
		{"Редута", "Reduta"},
		{"Сердика", "Serdika"},
		{"Симеоново", "Simeonovo"},
		{"Слатина", "Slatina"},
		{"Славия", "Slaviya"},
		{"Стрелбище", "Strelbishte"},
		{"Студентски град", "Studentski city", "Studentski Grad", "Studentski grad"},
		{"Сухата река", "Suhata Reka", "Суха река", "Suha Reka"},
		{"Света Троица", "Sveta Troitsa"},
		{"Свобода", "Svoboda"},
		{"Толстой", "Tolstoy", "Лев Толстой", "Lev Tolstoy"},
		{"Витоша", "Vitosha"},
		{"Връбница 2", "Vrabnitsa 2"},
		{"Яворов", "Yavorov"},
		{"Захарна фабрика", "Zaharna Fabrika"},
		{"Зона Б-18", "Zona B18", "Зона Б 18", "Zone B-18"},
		{"Зона Б-19", "Zona B-19", "Zona B19", "Зона Б 19", "Zone B-19"},
		{"Зона Б-5", "Zona B-5", "Zona B5", "Zone B5", "Zone B-5"},
		{"Зона Б-5-3", "Zona B-5-3", "Zone B-5-3"},
		{"в.з. Американски колеж", "в.з.Американски колеж"},
		{"в.з. Киноцентъра", "в.з.Киноцентъра"},
		{"в.з. Малинова долина", "в.з.Малинова долина"},
		{"в.з. Симеоново - Драгалевци", "в.з.Симеоново - Драгалевци", "v.z.Simeonovo - Dragalevtsi"},
		{"Люлин 7", "Lyulin 7"},
		{"Люлин", "Lyulin"},
		{"Надежда", "Nadezhda"},
		{"Дружба", "Druzhba"},
		{"Младост", "Mladost"},
		{"Връбница 1", "Vrabnitsa 1"},
		{"Красна поляна", "Krasna Polyana"},
		{"Суходол", "Suhodol"},
		{"Кремиковци", "Kremikovtsi"},
		{"Бенковски", "Benkovski"},
		{"Илиянци", "Iliyantsi"},
		{"Враждебна", "Vrazhdebna"},
		{"Крива река", "Kriva reka"},
		{"Западен парк", "Zapaden park"},
		{"Манастирски ливади - изток", "Manastirski Livadi East"},
		{"Манастирски ливади - запад", "Manastirski Livadi West"},
	}
	names := map[string]string{}
	for _, group := range groups {
		for _, name := range group {
			for _, prefix := range []string{"", "ж.к. ", "жк. ", "кв. "} {
				names[prefix+strings.ToLower(name)] = group[0]
			}
		}
	}
	// Sofia municipality settlements appear with and without a prefix in
	// portal headings. Keep villa zones and the Oblast aliases independent.
	for bg, en := range map[string]string{
		"Банкя": "Bankya", "Бухово": "Buhovo", "Нови Искър": "Novi Iskar",
	} {
		for _, name := range []string{strings.ToLower(bg), strings.ToLower(en)} {
			for _, prefix := range []string{"", "гр.", "гр. ", "град ", "city "} {
				names[prefix+name] = "гр. " + bg
			}
		}
	}
	for bg, en := range map[string]string{
		"Балша": "Balsha", "Бистрица": "Bistritsa", "Бусманци": "Busmantsi",
		"Владая": "Vladaya", "Войнеговци": "Voynegovtsi", "Волуяк": "Voluyak",
		"Герман": "German", "Горни Богров": "Gorni Bogrov", "Горни Лозен": "Gorni Lozen",
		"Доброславци": "Dobroslavtsi", "Долни Богров": "Dolni Bogrov", "Долни Лозен": "Dolni Lozen",
		"Долни Пасарел": "Dolni Pasarel", "Железница": "Zheleznitsa", "Желява": "Zhelyava",
		"Житен": "Zhiten", "Иваняне": "Ivanyane", "Казичене": "Kazichene",
		"Клисура": "Klisura", "Кокаляне": "Kokalyane", "Кривина": "Krivina",
		"Кубратово": "Kubratovo", "Кътина": "Katina", "Локорско": "Lokorsko",
		"Мало Бучино": "Malo Buchino", "Мировяне": "Mirovyane", "Мрамор": "Mramor",
		"Мърчаево": "Marchaevo", "Негован": "Negovan", "Панчарево": "Pancharevo",
		"Подгумер": "Podgumer", "Световрачене": "Svetovrachene", "Чепинци": "Chepintsi", "Яна": "Yana",
	} {
		for _, name := range []string{strings.ToLower(bg), strings.ToLower(en)} {
			for _, prefix := range []string{"", "с.", "с. ", "село ", "village ", "village of "} {
				names[prefix+name] = "с. " + bg
			}
			names[name+" village"] = "с. " + bg
		}
	}
	return names
}()

func cityName(raw string) string {
	raw = strings.TrimSpace(raw)
	if name, ok := cityAliases[strings.ToLower(raw)]; ok {
		return name
	}
	return raw
}
