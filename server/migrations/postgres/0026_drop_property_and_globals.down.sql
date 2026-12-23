-- 0026 回滚：重建公共属性表（结构同 0001_init）；全局变量（scope=3）已删，无法还原行。
CREATE TABLE "property" (
  "id" bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  "tag" text NOT NULL, "tag_name" text NOT NULL, "description" text
);
