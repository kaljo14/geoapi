UPDATE sources SET allowed_scope='https://address.bg/sale/sofia/l4451?estateTypes=2,3,4,5,12,17,18'
WHERE source='address_sale' AND allowed_scope='https://address.bg/sale/sofia/l4451?estateTypes=2,3,4,5,12,15,17,18';

UPDATE sources SET fetch_policy=CASE WHEN source='imoti_sale' THEN 'Sofia apartment sales' ELSE 'Sofia apartment sale catalogues' END
WHERE source IN ('address_sale','home2u_sale','bgproperties_sale','imoti_sale');
