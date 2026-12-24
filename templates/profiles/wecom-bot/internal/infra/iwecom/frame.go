package iwecom

import "encoding/json"

// 每一帧都是一个 JSON 对象，cmd 说明它是什么。回执没有 cmd，靠 headers.req_id 对应到请求。
const (
	cmdSubscribe = "aibot_subscribe"      // 发：连上后的第一帧，说明是哪个机器人
	cmdPing      = "ping"                 // 发：心跳
	cmdReply     = "aibot_respond_msg"    // 发：回复一条消息
	cmdMessage   = "aibot_msg_callback"   // 收：用户的消息
	cmdEvent     = "aibot_event_callback" // 收：事件
)

// eventDisconnected 是“被新连接踢掉”的事件类型，收到后企业微信会断开这条连接。
const eventDisconnected = "disconnected_event"

// headers 是帧头。
type headers struct {
	ReqID string `json:"req_id"`
}

// outFrame 是发给企业微信的一帧。
type outFrame struct {
	Cmd     string  `json:"cmd"`
	Headers headers `json:"headers"`
	Body    any     `json:"body,omitempty"` // 心跳没有 body
}

// inFrame 是企业微信发来的一帧：Cmd 为空时是回执，看 ErrCode 和 ErrMsg，不然看 Body。
type inFrame struct {
	Cmd     string          `json:"cmd"`
	Headers headers         `json:"headers"`
	Body    json.RawMessage `json:"body"`
	ErrCode int             `json:"errcode"`
	ErrMsg  string          `json:"errmsg"`
}

// err 返回回执里的错误，成功时返回 nil。
func (f inFrame) err() error {
	if f.ErrCode == 0 {
		return nil
	}
	return &APIError{Code: f.ErrCode, Msg: f.ErrMsg}
}

// message 从 cmdMessage 的帧里取出用户的消息。
func (f inFrame) message() (*Message, error) {
	var body struct {
		MsgID    string `json:"msgid"`
		ChatID   string `json:"chatid"`
		ChatType string `json:"chattype"`
		From     struct {
			UserID string `json:"userid"`
		} `json:"from"`
		MsgType string `json:"msgtype"`
		Text    struct {
			Content string `json:"content"`
		} `json:"text"`
		Voice struct {
			Content string `json:"content"`
		} `json:"voice"`
	}
	if err := json.Unmarshal(f.Body, &body); err != nil {
		return nil, err
	}
	m := &Message{
		ReqID:    f.Headers.ReqID,
		MsgID:    body.MsgID,
		ChatID:   body.ChatID,
		ChatType: body.ChatType,
		UserID:   body.From.UserID,
		Type:     body.MsgType,
	}
	switch body.MsgType {
	case "text":
		m.Text = body.Text.Content
	case "voice":
		m.Text = body.Voice.Content
	}
	return m, nil
}

// eventType 从 cmdEvent 的帧里取出事件类型，看不懂时返回空串。
func (f inFrame) eventType() string {
	var body struct {
		Event struct {
			EventType string `json:"eventtype"`
		} `json:"event"`
	}
	if err := json.Unmarshal(f.Body, &body); err != nil {
		return ""
	}
	return body.Event.EventType
}

// subscribeBody 是 cmdSubscribe 的 body。
type subscribeBody struct {
	BotID  string `json:"bot_id"`
	Secret string `json:"secret"`
}

// replyBody 是 cmdReply 的 body，这个包只发流式回复，MsgType 总是 stream。
type replyBody struct {
	MsgType string     `json:"msgtype"`
	Stream  streamBody `json:"stream"`
}

// streamBody 是流式回复的内容：ID 相同的几次回复显示成同一条，Content 每次都是全文。
type streamBody struct {
	ID      string `json:"id"`
	Finish  bool   `json:"finish"`
	Content string `json:"content"`
}
