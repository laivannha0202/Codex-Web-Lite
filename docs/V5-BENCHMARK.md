# Số đo cây tiến trình Windows x64 Gateway V6

Windows x64 build 26100.9974, Go 1.27.4, Edge 158.0.4370.45. So sánh Gateway chưa mở browser với cùng Gateway trong lúc khởi tạo/mở lại Edge profile mới qua Dashboard. Startup `Start-Process` đến `/health` 200 là 189 ms. Dùng `go run ./scripts/gateway-bench -pids <pid-gateway> -duration 8s` để lấy mẫu Windows Process Snapshot. Công cụ theo dõi tất cả descendant quan sát được theo PID và thời điểm tạo, kể cả sau khi cha dừng. Working set là tổng working set của các process đọc được, có thể đếm nhiều lần các trang chia sẻ.

| Workload | Mẫu | Peak process | Peak working set | Peak handles | CPU quan sát | Mẫu thiếu số liệu |
|---|---:|---:|---:|---:|---:|---:|
| Gateway trước khi mở Edge | 18 | 2 | 24.797.184 byte | 269 | 31,25 ms | 0 |
| Gateway và Edge profile mới | 72 | 23 | 1.418.919.936 byte | 8.237 | 15.625 ms | 4 |
| Đóng profile fixture và dừng Gateway | 37 | 24 | 1.616.707.584 byte | 8.837 | 19.078,125 ms | 3 |

Gateway thoát với mã 0. Sau khi đóng cửa sổ và dừng tiến trình Edge thuộc fixture còn chạy, monitor ghi 0 process của cây thử nghiệm. Các mẫu thiếu số liệu xảy ra khi process ngắn hạn không còn đọc được lúc lấy mẫu. CPU chỉ tính khoảng quan sát của từng PID; lấy mẫu có thể bỏ lỡ child sống ngắn hơn khoảng lấy mẫu.

Benchmark này có Gateway, conhost và cây Edge thật. Chưa có Claude và tunnel trong cùng workload Web live. So sánh v6.2.1, time to first delta, tool round-trip, tải song song và soak lâu vẫn `NOT-TESTED`.
