package httpsrv

import (
	"aiapigo/internal/redisclient"
	"encoding/json"
	"strconv"
	"time"
)

// The id and principal keys are updated in one Redis transaction. The common hash
// tag lets Redis place all session keys for a deployment in one slot.
type sharedSessions struct {
	pool *redisclient.Pool
	idle func() int
}

const sessionScript = `
local base = KEYS[1]
local op,id,principal,payload = ARGV[1],ARGV[2],ARGV[3],ARGV[4]
local now=tonumber(redis.call('TIME')[1])
local ttl=tonumber(ARGV[5])
local key=base..'id:'..id
if op=='new' then
 if principal~='' then
  local old=redis.call('GET',base..principal)
  if old then redis.call('DEL',base..'id:'..old) end
  redis.call('SET',base..principal,id,'EX',ttl)
 end
 redis.call('HSET',key,'payload',payload,'index',principal,'seen',now)
 redis.call('EXPIRE',key,ttl)
 return 1
end
if op=='revoke' then
 local old=redis.call('GET',base..principal)
 if not old or id==old then return 0 end
 redis.call('DEL',base..principal)
 return redis.call('DEL',base..'id:'..old)
end
local p=redis.call('HGET',key,'index')
if not p then return nil end
if p~='' and redis.call('GET',base..p)~=id then return nil end
if op=='delete' or now-tonumber(redis.call('HGET',key,'seen'))>=ttl then
 redis.call('DEL',key)
 if p~='' then redis.call('DEL',base..p) end
 return nil
end
if op=='touch' then
 redis.call('HSET',key,'seen',now)
 redis.call('EXPIRE',key,ttl)
 if p~='' then redis.call('EXPIRE',base..p,ttl) end
end
return redis.call('HGET',key,'payload')
`

func (s *sharedSessions) run(op, id string, uid int, kind, data string, mins int) (any, error) {
	idx := ""
	if uid > 0 {
		idx = kind + ":" + strconv.Itoa(uid)
	}
	if mins <= 0 {
		mins = sessionIdleDefaultMin
	}
	return s.pool.Do("EVAL", sessionScript, 1, s.pool.Key("{sessions}:v1:"), op, id, idx, data, mins*60)
}
func (s *sharedSessions) save(id string, v *session) bool {
	b, _ := json.Marshal(v)
	n, err := s.run("new", id, v.UID, v.Kind, string(b), s.idle())
	return err == nil && n == int64(1)
}
func (s *sharedSessions) read(id, op string, mins int) (*session, bool) {
	if len(id) != 32 {
		return nil, false
	}
	v, err := s.run(op, id, 0, "", "", mins)
	data, ok := v.(string)
	var sess session
	if err != nil || !ok || json.Unmarshal([]byte(data), &sess) != nil {
		return nil, false
	}
	sess.LastActive = time.Now()
	return &sess, true
}
func (s *Server) UseRedisSessions() {
	s.sess.remote = &sharedSessions{s.App.Redis, s.sessionIdleTimeoutMin}
}
