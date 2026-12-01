-- Seed the disposable panel before first boot. Only the local echo origin is
-- reachable through the test proxy. The API inbound belongs to Xray itself.
CREATE TABLE settings (id integer primary key autoincrement, key text, value text);
INSERT INTO settings(key,value) VALUES
('xrayTemplateConfig','{
 "api":{"tag":"api","services":["HandlerService","StatsService","LoggerService","RoutingService"]},
 "stats":{},
 "policy":{"levels":{"0":{"statsUserUplink":true,"statsUserDownlink":true}},"system":{"statsInboundUplink":true,"statsInboundDownlink":true}},
 "inbounds":[{"tag":"api","listen":"127.0.0.1","port":62789,"protocol":"tunnel","settings":{"rewriteAddress":"127.0.0.1"}}],
 "outbounds":[{"tag":"blocked","protocol":"blackhole"},{"tag":"echo","protocol":"freedom","settings":{"finalRules":[{"action":"allow","ip":["127.0.0.1"],"port":"18080"},{"action":"block"}]}}],
 "routing":{"rules":[{"type":"field","inboundTag":["api"],"outboundTag":"api"},{"type":"field","ip":["127.0.0.1"],"port":"18080","outboundTag":"echo"}]}
}');
