# Phép đo hiệu năng Gateway V3

Đo trên Windows 11 24H2 x64, build 26100.9974, Go 1.27.4. Bản EXE dùng `CGO_ENABLED=0`, `-trimpath` và bỏ symbol debug. Manifest SHA-256 được sinh từ cùng lần build.

| Gate | Cách đo | Trạng thái |
|---|---|---|
| Kích thước EXE | Lấy số byte từ release script và xác minh SHA-256 | PASS-LOCAL |
| Idle | EXE thật ở trạng thái chờ consent. Mười mẫu cách nhau một giây sau warm-up. | Working set 24,96 MiB, private bytes 48,18 MiB, chênh CPU time 0,0 ms ở độ phân giải ghi nhận trong chín giây. |
| Full coding workload | Golden với Claude Code và account được cấp quyền. Ghi thời gian tới text đầu tiên, thời gian toàn turn, usage provider, số tool và test retry. | BLOCKED |
| Soak | Chạy nhiều workspace cô lập trên cùng bản EXE, đo stream lỗi, socket/process tồn dư, working set và số goroutine qua thời gian. | NOT TESTED |
| So sánh upstream | Đo cùng máy và cùng workload, ghi phiên bản, provider, số lượt và điều kiện warm/cold. | NOT TESTED |

Số đo fixture không đại diện cho độ trễ hoặc throughput suy luận ChatGPT.
