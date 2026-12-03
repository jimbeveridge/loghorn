package ingest

// Stack-trace fixtures shared by the joiner, Rejoins and log-file tests.
var (
	pyTrace = []string{
		"Traceback (most recent call last):",
		`  File "/srv/app/orders.py", line 42, in save`,
		"    db.insert(order)",
		`  File "/srv/app/db.py", line 17, in insert`,
		"    raise ValueError(\"boom\")",
		"ValueError: boom",
	}
	javaTrace = []string{
		"2026-12-03 14:02:11.123 ERROR [main] c.e.OrderService - failed to save order",
		"java.lang.NullPointerException: null",
		"\tat com.example.OrderService.save(OrderService.java:42)",
		"\tat com.example.OrderController.post(OrderController.java:19)",
		"Caused by: java.sql.SQLException: connection closed",
		"\tat com.example.Db.insert(Db.java:7)",
		"\t... 3 more",
	}
	goPanic = []string{
		"panic: runtime error: index out of range [3] with length 3",
		"",
		"goroutine 1 [running]:",
		"main.(*Server).handle(0xc000012345, {0x1, 0x2})",
		"\t/app/server.go:31 +0x1d",
		"main.main()",
		"\t/app/main.go:9 +0x1d",
		"",
		"goroutine 7 [chan receive]:",
		"main.worker(0xc000010000)",
		"\t/app/main.go:20 +0x2a",
		"created by main.main in goroutine 1",
		"\t/app/main.go:8 +0x3c",
		"exit status 2",
	}
)
