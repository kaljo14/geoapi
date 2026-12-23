INSERT INTO sources(source,owner_name,allowed_scope,fetch_policy,parser_version,expected_cadence)
VALUES ('address_oblast_sale','GeoPulse','https://address.bg/sale/sofiya/r22?estateTypes=6,15',
        'Sofia Oblast houses and land for sale','address_oblast_sale-v1','6 hours'),
       ('bgproperties_oblast_sale','GeoPulse','https://www.bulgarianproperties.com/Properties_near_the_town_of_Sofia/index.html',
        'Sofia Oblast houses and land for sale','bgproperties_oblast_sale-v1','6 hours'),
       ('home2u_oblast_sale','GeoPulse','https://home2u.bg/en/?offer_type=907&city=1096&property_type=922,925',
        'Sofia Oblast houses and land for sale','home2u_oblast_sale-v1','6 hours'),
       ('imoti_oblast_sale','GeoPulse','https://imoti.bg/продажби/di:софия-област',
        'Sofia Oblast houses and land for sale','imoti_oblast_sale-v1','6 hours'),
       ('imot_oblast_sale','GeoPulse','https://www.imot.bg/obiavi/prodazhbi/oblast-sofiya',
        'Sofia Oblast houses and land for sale','imot_oblast_sale-v1','6 hours')
ON CONFLICT (source) DO NOTHING;
