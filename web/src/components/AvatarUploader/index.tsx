import { Avatar, App, Upload } from 'antd';
import type { UploadProps } from 'antd';
import { PlusOutlined, LoadingOutlined } from '@ant-design/icons';
import React, { useState } from 'react';
import { api } from '@/services/api/client';

interface AvatarUploaderProps {
  /** 当前头像 URL（http(s) 或 /api/uploads/ 相对路径） */
  value?: string;
  /** 上传成功回调，传入返回的 url */
  onChange?: (url: string) => void;
  /** 头像形状：circle（Team/用户）/ square（Agent 圆角方），默认 circle */
  shape?: 'circle' | 'square';
  /** 头像尺寸 px，默认 96 */
  size?: number;
}

/** POST /api/uploads 响应体（add-avatar-uploads：{ url: "/api/uploads/{key}" }） */
type UploadResponse = { url: string };

/** antd v6 Upload.customRequest 第一参数类型（从公开 UploadProps 推导，避免依赖底层 rc-upload 包路径） */
type CustomRequestOption = Parameters<
  NonNullable<UploadProps['customRequest']>
>[0];

/**
 * 通用头像上传组件。
 *
 * 当前头像 + 右下角「+」覆盖层，点击触发文件选择，上传中显示 loading，
 * 上传完成调 POST /api/uploads 拿回 url 调 onChange(url)。
 *
 * 作为 ProForm / Form 受控字段使用（value/onChange），纯上传不保留 URL 手填。
 * 依赖 add-avatar-uploads 的 POST /api/uploads 端点。
 */
const AvatarUploader: React.FC<AvatarUploaderProps> = ({
  value,
  onChange,
  shape = 'circle',
  size = 96,
}) => {
  const { message } = App.useApp();
  const [loading, setLoading] = useState(false);

  const handleUpload = async (option: CustomRequestOption) => {
    const file = option.file as File;
    if (!file.type.startsWith('image/')) {
      message.error('仅支持图片文件');
      option.onError?.(new Error('not image'));
      return;
    }
    if (file.size > 2 * 1024 * 1024) {
      message.error('图片大小不能超过 2MB');
      option.onError?.(new Error('too large'));
      return;
    }
    setLoading(true);
    try {
      const res = await api.upload<UploadResponse>('/api/uploads', file);
      onChange?.(res.url);
      message.success('头像上传成功');
      option.onSuccess?.(res);
    } catch (err) {
      // 全局拦截器已提示，这里兜底
      option.onError?.(err instanceof Error ? err : new Error('upload failed'));
    } finally {
      setLoading(false);
    }
  };

  return (
    <Upload
      accept="image/*"
      showUploadList={false}
      customRequest={handleUpload}
      disabled={loading}
    >
      <div
        style={{
          position: 'relative',
          width: size,
          height: size,
          cursor: loading ? 'not-allowed' : 'pointer',
        }}
      >
        <Avatar
          src={value || undefined}
          shape={shape}
          size={size}
          style={{
            border: '1px solid #EBEEF5',
            backgroundColor: '#FAFAFA',
            color: '#BFBFBF',
          }}
        >
          {!value && <PlusOutlined style={{ fontSize: size * 0.28 }} />}
        </Avatar>
        {value && (
          <div
            style={{
              position: 'absolute',
              right: -2,
              bottom: -2,
              width: size * 0.32,
              height: size * 0.32,
              borderRadius: shape === 'circle' ? '50%' : 4,
              backgroundColor: '#1677FF',
              color: '#FFF',
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              border: '2px solid #FFF',
            }}
          >
            {loading ? (
              <LoadingOutlined style={{ fontSize: size * 0.16 }} />
            ) : (
              <PlusOutlined style={{ fontSize: size * 0.16 }} />
            )}
          </div>
        )}
        {loading && !value && (
          <div
            style={{
              position: 'absolute',
              inset: 0,
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'center',
              borderRadius: shape === 'circle' ? '50%' : 8,
              backgroundColor: 'rgba(255,255,255,0.6)',
            }}
          >
            <LoadingOutlined style={{ fontSize: size * 0.24 }} />
          </div>
        )}
      </div>
    </Upload>
  );
};

export default AvatarUploader;
