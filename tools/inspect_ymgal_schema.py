import os
import shutil
import sqlite3

src = r"C:\Users\Administrator\Desktop\ZeroBot-Plugin-QQOfficial\data\Ymgal\ymgal.db"
dst = os.path.join(os.environ["TEMP"], "ymgal_schema.db")
shutil.copyfile(src, dst)
conn = sqlite3.connect(dst)
print("tables:", conn.execute("select name from sqlite_master where type='table'").fetchall())
for name, sql in conn.execute("select name, sql from sqlite_master where type='table'"):
    print(name, "=>", sql)
row = conn.execute("select * from ymgal where picture_list != '' limit 1").fetchone()
print("sample row:", row)
