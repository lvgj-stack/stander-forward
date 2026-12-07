# MySQL 备份

集群内的 MySQL（命名空间 `mysql`，`mysql:8.0.23`）是单实例，数据在 **k8s-01** 的 local PV 上。
`backup.yaml` 里的 CronJob 每天 03:30（北京时间）在 **k8s-02** 上逐库 `mysqldump`，写到 k8s-02 的
`/var/backups/mysql/<时间戳>/`，保留 14 天。

```
/var/backups/mysql/20261207-042544/     # 目录名是 UTC 时间
  mysql.sql.gz  stander.sql.gz  stander_test.sql.gz  nyanpass.sql.gz  wewe_rss.sql.gz
  SHA256SUMS
```

- 除 `information_schema` / `performance_schema` / `sys` 外的每个库都导出成单独文件，新建的库会被自动包含。
- 每个文件都检查 gzip 完整性和 `-- Dump completed` 结尾，全部成功后才从 `.tmp-*` 改名为正式目录，
  所以能看到的时间戳目录都是完整备份。
- 备份仍在同一个集群里，只能防 k8s-01 单机故障；需要异地备份时再加对象存储同步。

## 常用命令

```bash
kubectl apply -f deploy/mysql/backup.yaml
kubectl -n mysql create job --from=cronjob/mysql-backup mysql-backup-now   # 立即备份一次
kubectl -n mysql get jobs                                                   # 查看最近的备份任务
kubectl -n mysql logs job/<job 名>
ssh k8s-02 ls -l /var/backups/mysql                                         # 查看备份文件
```

## 恢复

`--databases` 导出的文件自带 `CREATE DATABASE` 和 `USE`，导入时会**覆盖同名库中的表**。
先在 k8s-02 上校验文件：

```bash
cd /var/backups/mysql/<时间戳> && sha256sum -c SHA256SUMS
```

恢复单个库（例如 `stander`）。建议先停掉写入方（`kubectl -n stander-forward scale deploy/stander-controller deploy/naive-admin-go --replicas=0`）：

```bash
ssh k8s-02 cat /var/backups/mysql/<时间戳>/stander.sql.gz | gunzip | \
  kubectl -n mysql exec -i mysql-0 -- sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD"'
```

`mysql.sql.gz` 是系统库（账号和权限）。只有在整台 MySQL 重建时才需要导入，并且要用同一个 MySQL 版本，导入后执行 `FLUSH PRIVILEGES`。

恢复演练（2026-12-07）：在 k8s-02 上起临时 `mysql:8.0.23` 导入 `stander.sql.gz`，15 张表的逐表行数与生产一致。
