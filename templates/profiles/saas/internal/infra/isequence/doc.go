// Package isequence 发号：在调用方的事务里从同一库的表 sequence 领下一个编号，如租户编号 GS000001、账号编号 00000001。
// 同时来领不会重号，事务回滚时号也退回去，不留空缺。
//
// 公共库和每个业务库各有一张 sequence。租户和账号在公共库创建，使用 iscope.Public.Transaction。
// 业务库里的记录在 iscope.Business.Transaction 内领号并写入，号段按当前租户隔离。
// Define、Defined、Next 都要传入事务回调收到的 ctx。只借库而没有开事务时，返回包装 iscope.ErrScopeNotFound 的错误。
//
// 表里一行是一个号段，按租户和名字区分，记着已经发到几、编号怎么拼：前缀 + 分隔符 + 前面补 0 的序号。
//
//	TenantCode   租户编号，全平台共用一个号段（租户 ID 是 0），由迁移建好
//	AccountCode  账号编号，每家租户各数各的，建第一个账号的模块用 Define 建
//
// Next 领下一个编号，号段还没建时返回 ErrNotDefined，不会自己建：编号长什么样由调用方定，用 Define 建好再领：
//
//	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
//		code, err := isequence.Next(ctx, 0, isequence.TenantCode, now)
//		if err != nil {
//			return err
//		}
//		db, err := iscope.DB(ctx, iscope.Public)
//		if err != nil {
//			return err
//		}
//		return db.Create(&record{Code: code, CreatedAt: now}).Error
//	})
//
// # 用的时候要注意
//
//   - 必须在事务里调，领号和用这个号写的记录在同一个事务里。写入失败时把错误返回给事务回调，让已领的号随记录一起回滚。
//   - 从领号到事务结束，别人都领不了同一个号段，只能等着。事务里不要做慢的事，如调外部接口、算密码的哈希；
//     领号尽量往后放。
//   - 不知道号段建没建过时，先用 Defined 判断，没有就 Define，再领。先调 Next、看到 ErrNotDefined 再建，
//     在 MySQL 上几个人同时做就会死锁。
//   - 一个事务要领几个号段时，各处按同样的顺序领，不然两个事务会互相等，成了死锁。
//
// 现在的时间由调用方传进来（参数 now），只用来写 created_at、updated_at，存成 UTC。
//
// 包名里的 i 表示 infra：项目自己的基础库都放在 internal/infra/，包名以 i 开头。
package isequence
