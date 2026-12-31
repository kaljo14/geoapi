CASE WHEN p.source IN ('imot','imot_sale') AND p.lifecycle='active'
 AND p.missing_count=0 AND p.location IS NULL
THEN (
  SELECT jsonb_build_object('kind',parts[6],'name',replace(parts[7],'-',' '),'source','imot_url')
  FROM regexp_match(p.url,
    '^https://www[.]imot[.]bg/obiava-([12])[a-z]([0-9]{15})-(dava-pod-naem|prodava)-([a-z-]+)-grad-sofiya-([a-z0-9]+(?:-[a-z0-9]+)*)-(ul|bul|pl)-([a-z0-9]+(?:-[a-z0-9]+)*)$'
  ) AS clue(parts)
  WHERE parts[2]=p.external_id
    AND ((p.source='imot' AND parts[1]='2' AND parts[3]='dava-pod-naem')
      OR (p.source='imot_sale' AND parts[1]='1' AND parts[3]='prodava'))
    AND parts[4]=CASE p.category
      WHEN 'Shop' THEN 'magazin' WHEN 'Office' THEN 'ofis'
      WHEN 'Заведение' THEN 'zavedenie' WHEN 'Склад' THEN 'sklad'
      WHEN 'Пром. помещение' THEN 'promishleno-pomeshtenie' WHEN 'Хотел' THEN 'hotel'
      ELSE CASE WHEN p.category IN (
        'Търговски комплекс','Фабрика/завод','Автомивка','Автосервиз','Бензиностанция/газстанция',
        'Аптека','Клиника','Лекарски кабинет','Стоматологичен кабинет','Банков офис','Детски център',
        'Дом за възрастни хора','Фитнес зала','Фризьорски/козметичен салон','Спа/соларно студио',
        'Фотографско студио','Ферма','Соларен парк') THEN 'biznes-imot' END END
    -- Require the entire district, including its subdivision. Never
    -- reverse-transliterate a street into a guessed Bulgarian address.
    AND parts[5]=(
      SELECT trim(both '-' FROM regexp_replace(string_agg(
        CASE ch WHEN 'ж' THEN 'zh' WHEN 'ц' THEN 'ts' WHEN 'ч' THEN 'ch' WHEN 'ш' THEN 'sh'
          WHEN 'щ' THEN 'sht' WHEN 'ю' THEN 'yu' WHEN 'я' THEN 'ya'
          ELSE translate(ch,'абвгдезийклмнопрстуфхъь','abvgdeziyklmnoprstufhay') END,
        '' ORDER BY pos),'[^a-z0-9]+','-','g'))
      FROM string_to_table(lower(p.neighborhood),NULL) WITH ORDINALITY AS letters(ch,pos)
    )
    AND length(parts[7]) BETWEEN 2 AND 65
    -- Three complete date names also attested in the Sofia cadastre.
    AND (parts[7] ~ '^[a-z]+(-[a-z]+)*$' OR
         (parts[6]='ul' AND parts[7] IN ('8-mi-dekemvri','6-ti-septemvri','11-ti-avgust')))
    AND parts[5] !~ '(^|-)(ul|bul|pl|bl)(-|$)'
    AND parts[7] !~ '(^|-)(ul|bul|pl|bl|blok|nomer|do|sreshtu|zad|mezhdu|blizost|ofis|et|vhod|vh|etazh|parter)(-|$)'
    -- Proximity, alternatives, agency and placeholder text are not names.
    -- Keep valid compound names containing "na", such as Zname na mira.
    AND parts[7] !~ '(^|-)(bez|adres|ne|ili|rayona|blizo|ugala|agal|posoka|pred|nad|pod|metra|kv|kompleks|sgrada)(-|$)'
    AND parts[7] !~ '(^|-)(metro|agent|agenc|telefon|posochen|parkiran)[a-z]*(-|$)'
    AND parts[7] !~ '(^|-)(kontakt|nyama|neizvest|neposoch|zapitvan|dogovaryan|informatsi|utochnyav|skrit|anonim|posrednik|broker|naemodatel|ogled)[a-z]*(-|$)'
) END
