package com.example.mapper;

import com.example.domain.User;
import com.example.dto.UserDto;

public final class UserMapper {
    public static UserDto toDto(User u) {
        return UserDto.builder().id(u.getId()).email(u.getEmail()).build();
    }

    public static User fromDto(UserDto d) { // dead
        return new User();
    }
}
