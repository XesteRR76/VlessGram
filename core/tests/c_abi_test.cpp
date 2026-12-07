#include "vless_core.h"

#include <atomic>
#include <cassert>
#include <chrono>
#include <condition_variable>
#include <cstdint>
#include <cstring>
#include <iostream>
#include <mutex>
#include <string>
#include <thread>
#include <vector>

namespace {

struct CallbackState {
    std::mutex mu;
    std::condition_variable cv;
    std::atomic<uint32_t> seen_events{0};
    bool eof{false};
    bool err{false};
};

void on_event(vless_conn_t /*conn*/, uint32_t events, uintptr_t user_data) {
    auto* st = reinterpret_cast<CallbackState*>(user_data);
    st->seen_events.fetch_or(events, std::memory_order_relaxed);
    std::lock_guard<std::mutex> lock(st->mu);
    if (events & VLESS_EVENT_EOF) {
        st->eof = true;
    }
    if (events & VLESS_EVENT_ERROR) {
        st->err = true;
    }
    st->cv.notify_all();
}

void test_abi_contract() {
    assert(vless_core_init() == VLESS_OK);
    const char* ver = vless_core_get_version();
    assert(ver != nullptr && std::strlen(ver) > 0);
    std::cout << "[C++ ABI] Version: " << ver << "\n";

    vless_engine_t eng = vless_core_create();
    assert(eng != 0);

    char norm[4096] = {};
    char errbuf[1024] = {};
    const char* valid_uri =
        "vless://11111111-2222-3333-4444-555555555555@example.com:443"
        "?encryption=none&security=reality&type=xhttp&sni=cdn.example.com"
        "&fp=chrome&pbk=abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG&sid=01ab"
        "&spx=%2F&path=%2Fxhttp&mode=stream-one#Test%20Node";

    int32_t rc = vless_core_validate_config(valid_uri, norm, sizeof(norm), errbuf, sizeof(errbuf));
    assert(rc == VLESS_OK);
    assert(std::string(norm).find("example.com") != std::string::npos);

    const char* bad_uri = "vless://bad-uuid@example.com:443?security=tls&type=tcp";
    rc = vless_core_validate_config(bad_uri, norm, sizeof(norm), errbuf, sizeof(errbuf));
    assert(rc == VLESS_ERR_CONFIG);
    assert(std::strlen(errbuf) > 0);

    char last_err[512] = {};
    assert(vless_core_get_last_error(0, last_err, sizeof(last_err)) == VLESS_OK);
    assert(std::strlen(last_err) > 0);

    char batch_json[4096] = {};
    rc = vless_core_parse_link(valid_uri, batch_json, sizeof(batch_json), errbuf, sizeof(errbuf));
    assert(rc == VLESS_OK);

    char rebuilt[2048] = {};
    rc = vless_core_build_link(norm, rebuilt, sizeof(rebuilt), errbuf, sizeof(errbuf));
    assert(rc == VLESS_OK);
    assert(std::string(rebuilt).rfind("vless://", 0) == 0);

    assert(vless_core_apply_config(eng, valid_uri) == VLESS_OK);
    assert(vless_core_apply_config(eng, bad_uri) == VLESS_ERR_CONFIG);

    // Invalid handles must fail cleanly without crashing
    uint8_t tmp[16];
    assert(vless_core_read(99999999ULL, tmp, sizeof(tmp), 0) == VLESS_ERR_INVALID_HANDLE);
    assert(vless_core_write(99999999ULL, tmp, sizeof(tmp), 0) == VLESS_ERR_INVALID_HANDLE);
    assert(vless_core_close(99999999ULL) == VLESS_ERR_INVALID_HANDLE);

    char stats[1024] = {};
    assert(vless_core_get_stats(eng, stats, sizeof(stats)) == VLESS_OK);
    std::cout << "[C++ ABI] Stats: " << stats << "\n";

    char logs[8192] = {};
    assert(vless_core_get_logs(logs, sizeof(logs)) == VLESS_OK);
    assert(std::string(logs).find("11111111-2222-3333-4444-555555555555") == std::string::npos);

    assert(vless_core_destroy(eng) == VLESS_OK);
    assert(vless_core_destroy(eng) == VLESS_ERR_INVALID_HANDLE);
    std::cout << "[C++ ABI] Contract tests passed.\n";
}

void run_live_echo_test(const std::string& cfg, const std::string& host, uint16_t port, int payload_bytes, int threads_count) {
    assert(vless_core_init() == VLESS_OK);
    vless_engine_t eng = vless_core_create();
    assert(eng != 0);
    assert(vless_core_apply_config(eng, cfg.c_str()) == VLESS_OK);

    auto worker = [&](int idx) {
        vless_conn_t conn = vless_core_connect(eng, host.c_str(), port, nullptr, 10000);
        assert(conn != 0);

        CallbackState st;
        assert(vless_core_set_event_callback(conn, &on_event, reinterpret_cast<uintptr_t>(&st)) == VLESS_OK);

        std::vector<uint8_t> send_buf(payload_bytes);
        for (int i = 0; i < payload_bytes; ++i) {
            send_buf[i] = static_cast<uint8_t>((i + idx * 17) & 0xff);
        }

        // Test partial / chunked writes
        size_t sent = 0;
        while (sent < send_buf.size()) {
            size_t chunk = std::min<size_t>(4096, send_buf.size() - sent);
            int32_t w = vless_core_write(conn, send_buf.data() + sent, static_cast<int32_t>(chunk), 10000);
            if (w <= 0) {
                char errbuf[512] = {};
                vless_core_get_last_error(conn, errbuf, sizeof(errbuf));
                std::cerr << "Write failed (" << w << "): " << errbuf << "\n";
                assert(false);
            }
            sent += static_cast<size_t>(w);
        }

        std::vector<uint8_t> recv_buf;
        recv_buf.reserve(send_buf.size());
        uint8_t rtmp[16384];
        while (recv_buf.size() < send_buf.size()) {
            int32_t r = vless_core_read(conn, rtmp, sizeof(rtmp), 15000);
            if (r <= 0) {
                char errbuf[512] = {};
                vless_core_get_last_error(conn, errbuf, sizeof(errbuf));
                std::cerr << "Read failed (" << r << ") after " << recv_buf.size() << " bytes: " << errbuf << "\n";
                assert(false);
            }
            recv_buf.insert(recv_buf.end(), rtmp, rtmp + r);
        }

        assert(recv_buf == send_buf);
        assert(vless_core_shutdown(conn, VLESS_SHUT_WR) == VLESS_OK);
        assert(vless_core_close(conn) == VLESS_OK);
        assert((st.seen_events.load() & VLESS_EVENT_CONNECTED) != 0);
    };

    std::vector<std::thread> pool;
    for (int i = 0; i < threads_count; ++i) {
        pool.emplace_back(worker, i);
    }
    for (auto& t : pool) {
        t.join();
    }

    char stats[1024] = {};
    assert(vless_core_get_stats(eng, stats, sizeof(stats)) == VLESS_OK);
    std::cout << "[C++ Live Echo] Success (" << threads_count << " threads x " << payload_bytes
              << " bytes). Stats: " << stats << "\n";

    assert(vless_core_destroy(eng) == VLESS_OK);
}

} // namespace

int main(int argc, char** argv) {
    if (argc == 1) {
        test_abi_contract();
        return 0;
    }

    std::string cfg;
    std::string host;
    uint16_t port = 0;
    int payload_bytes = 65536;
    int threads_count = 1;

    for (int i = 1; i < argc; ++i) {
        std::string arg = argv[i];
        if (arg == "--config" && i + 1 < argc) {
            cfg = argv[++i];
        } else if (arg == "--host" && i + 1 < argc) {
            host = argv[++i];
        } else if (arg == "--port" && i + 1 < argc) {
            port = static_cast<uint16_t>(std::stoi(argv[++i]));
        } else if (arg == "--bytes" && i + 1 < argc) {
            payload_bytes = std::stoi(argv[++i]);
        } else if (arg == "--threads" && i + 1 < argc) {
            threads_count = std::stoi(argv[++i]);
        }
    }

    if (cfg.empty() || host.empty() || port == 0) {
        std::cerr << "Usage: c_abi_test [--config <uri_or_json> --host <h> --port <p> [--bytes N] [--threads T]]\n";
        return 2;
    }

    run_live_echo_test(cfg, host, port, payload_bytes, threads_count);
    return 0;
}
